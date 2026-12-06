package localhost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
	"github.com/jorben/birdie/pkg/edit"
)

// Service 是 Agents 页用的一层：内置和用户目录里的声明、确认、检测和状态、接入和断开、同步
// （§6.1、§7）。方法可以在任何 goroutine 上调用；Rows 返回最近一次 Refresh 的结果。
type Service struct {
	M *Manager
	// Builtin 是内置声明；Dir 是用户目录（<桌面端数据目录>/agents）
	Builtin [][]byte
	Dir     string

	mu       sync.Mutex
	agents   []*agentdecl.Agent
	problems []agentdecl.LoadError
	confirms *agentdecl.Confirmations
	rows     map[string]Row
	// detected 是检测结果的缓存：检测要运行 Agent 的 --version，一分钟内不重复
	detected map[string]detectedAt
}

type detectedAt struct {
	d  Detected
	at time.Time
}

// Row 是 Agents 页的一行。
type Row struct {
	Agent    *agentdecl.Agent
	Detected Detected
	Status   Status
	// Current 是这个 Agent 的配置现在指向的地址（第一个 endpoint 字段的值；没有时为空）：接入前显示
	// “当前指向 X，断开时会还原到它”（§7.3 第 3 步）
	Current string
}

// NewService 建一个 Service 并加载声明。edit.MissingDir 指向这些声明的 dirEnv（magpie 的 appdir.Gone）。
func NewService(m *Manager, builtin [][]byte, dir string) (*Service, error) {
	s := &Service{M: m, Builtin: builtin, Dir: dir, rows: map[string]Row{}}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	edit.MissingDir = MissingDirHook(m.Env, s.Agents)
	return s, nil
}

// Reload 重新加载声明（用户目录里放进了新的）。
func (s *Service) Reload() error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	conf, err := agentdecl.OpenConfirmations(filepath.Join(s.Dir, "confirmed.json"))
	if err != nil {
		return err
	}
	agents, problems, err := agentdecl.Load(s.M.Env, s.Builtin, s.Dir, conf)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.agents, s.problems, s.confirms = agents, problems, conf
	s.mu.Unlock()
	return nil
}

// Agents 是加载好的全部声明（包括没确认的）。
func (s *Service) Agents() []*agentdecl.Agent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*agentdecl.Agent(nil), s.agents...)
}

// Problems 是没加载的声明和原因。
func (s *Service) Problems() []agentdecl.LoadError {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]agentdecl.LoadError(nil), s.problems...)
}

// Find 按 id 找声明。
func (s *Service) Find(id string) (*agentdecl.Agent, bool) {
	for _, a := range s.Agents() {
		if a.ID() == id {
			return a, true
		}
	}
	return nil, false
}

// Rows 是最近一次 Refresh 的结果，按声明的顺序；没确认的不在里面（§7.2：确认之前不为它读写任何文件）。
func (s *Service) Rows() []Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Row
	for _, a := range s.agents {
		if r, ok := s.rows[a.ID()]; ok && a.Confirmed {
			out = append(out, r)
		}
	}
	return out
}

// Unconfirmed 是用户目录里还没确认（或者内容变了要重新确认）的声明。
func (s *Service) Unconfirmed() []*agentdecl.Agent {
	var out []*agentdecl.Agent
	for _, a := range s.Agents() {
		if !a.Confirmed {
			out = append(out, a)
		}
	}
	return out
}

// Refresh 检测每个已确认的 Agent、读它的状态。cl 为 nil 表示实例连不上。
func (s *Service) Refresh(ctx context.Context, cl *client.Client) {
	var info *api.Info
	var models []api.Model
	var keys []api.Key
	if cl != nil {
		if in, err := cl.Info(ctx); err == nil {
			info = &in
			models, _ = cl.Models(ctx)
			keys, _ = cl.Keys(ctx)
		}
	}
	rows := map[string]Row{}
	for _, a := range s.Agents() {
		if !a.Confirmed {
			continue
		}
		r := Row{Agent: a, Detected: s.detect(ctx, a), Status: s.M.Check(a, info != nil, info, models, keys)}
		r.Current = current(s.M.Env, a)
		rows[a.ID()] = r
	}
	s.mu.Lock()
	s.rows = rows
	s.mu.Unlock()
}

func (s *Service) detect(ctx context.Context, a *agentdecl.Agent) Detected {
	s.mu.Lock()
	c, ok := s.detected[a.ID()]
	s.mu.Unlock()
	if ok && time.Since(c.at) < time.Minute {
		return c.d
	}
	d := s.M.Detect(ctx, a)
	s.mu.Lock()
	if s.detected == nil {
		s.detected = map[string]detectedAt{}
	}
	s.detected[a.ID()] = detectedAt{d, time.Now()}
	s.mu.Unlock()
	return d
}

// current 是 Agent 配置里第一个 endpoint 字段现在的值。
func current(env agentdecl.Env, a *agentdecl.Agent) string {
	files, err := a.Files(env)
	if err != nil {
		return ""
	}
	for i, f := range a.Decl.Files {
		for _, fl := range f.Fields {
			if fl.Kind != "endpoint" {
				continue
			}
			raw, ok, err := agentdecl.Read(files[i], f.Format, fl.Key)
			if err != nil || !ok {
				return ""
			}
			var v string
			if json.Unmarshal(raw, &v) != nil {
				v = string(raw)
			}
			return v
		}
	}
	return ""
}

// Confirm 记下所有者确认了 id 这份声明的现在的内容，并重新加载。
func (s *Service) Confirm(id string) error {
	a, ok := s.Find(id)
	if !ok {
		return errors.New("no such agent declaration")
	}
	s.mu.Lock()
	conf := s.confirms
	s.mu.Unlock()
	if err := conf.Confirm(id, a.Hash); err != nil {
		return err
	}
	return s.Reload()
}

// DryRun 是确认框里的试写差异（用占位的 key 和实例的第一个模型）。
func (s *Service) DryRun(ctx context.Context, cl *client.Client, id string) ([]agentdecl.Change, error) {
	a, ok := s.Find(id)
	if !ok {
		return nil, errors.New("no such agent declaration")
	}
	v := agentdecl.Vars{APIKey: "bk-the-key-birdie-will-issue-0000", Model: "provider/model", InstanceName: s.M.InstanceName}
	if cl != nil {
		if info, err := cl.Info(ctx); err == nil {
			v.Origin = info.InferenceURL
		}
		if list, err := cl.Models(ctx); err == nil {
			v.Models = models(list)
			if len(list) > 0 {
				v.Model = list[0].ID
			}
		}
	}
	if v.Origin == "" {
		v.Origin = "http://127.0.0.1:3525"
	}
	return agentdecl.DryRun(s.M.Env, a, v)
}

// SyncAll 把所有已接入的 Agent 同步到实例现在的推理地址和模型列表（§7.3“接入之后保持同步”）。
// 返回改了地址的 Agent 数。
func (s *Service) SyncAll(ctx context.Context, cl *client.Client) (moved int, err error) {
	var errs []error
	for _, a := range s.Agents() {
		rec, aerr := s.M.Applied(a.ID())
		if aerr != nil || rec == nil || !a.Confirmed {
			continue
		}
		if ok, err := s.M.SyncEndpoint(ctx, cl, a); err != nil {
			errs = append(errs, err)
		} else if ok {
			moved++
		}
		if _, err := s.M.SyncModels(ctx, cl, a); err != nil {
			errs = append(errs, err)
		}
	}
	return moved, errors.Join(errs...)
}

// instance 把可能为 nil 的客户端变成 Instance（nil 的 *client.Client 放进接口里不等于 nil）。
func instance(cl *client.Client) Instance {
	if cl == nil {
		return nil
	}
	return cl
}

// Connect 按 id 接入。
func (s *Service) Connect(ctx context.Context, cl *client.Client, id, model string) (Result, error) {
	a, ok := s.Find(id)
	if !ok {
		return Result{}, errors.New("no such agent declaration")
	}
	if cl == nil {
		return Result{}, errors.New("the instance is offline")
	}
	return s.M.Connect(ctx, cl, a, model)
}

// ChangeModel 按 id 换模型。
func (s *Service) ChangeModel(ctx context.Context, cl *client.Client, id, model string) (Result, error) {
	a, ok := s.Find(id)
	if !ok {
		return Result{}, errors.New("no such agent declaration")
	}
	if cl == nil {
		return Result{}, errors.New("the instance is offline")
	}
	return s.M.ChangeModel(ctx, cl, a, model)
}

// Disconnect 按 id 断开；实例连不上时只还原配置。
func (s *Service) Disconnect(ctx context.Context, cl *client.Client, id string) (DisconnectResult, error) {
	a, ok := s.Find(id)
	if !ok {
		return DisconnectResult{}, errors.New("no such agent declaration")
	}
	return s.M.Disconnect(ctx, instance(cl), a)
}

// DisconnectAll 断开所有接到本地实例的 Agent（卸载本地 Daemon 的第 1 步，§5.6）。返回没能吊销的 key 名。
func (s *Service) DisconnectAll(ctx context.Context, cl *client.Client) ([]string, error) {
	var notRevoked []string
	var errs []error
	for _, a := range s.Agents() {
		rec, err := s.M.Applied(a.ID())
		if err != nil {
			return nil, err
		}
		if rec == nil {
			continue
		}
		res, err := s.M.Disconnect(ctx, instance(cl), a)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if res.KeyNotRevoked != "" {
			notRevoked = append(notRevoked, res.KeyNotRevoked)
		}
	}
	return notRevoked, errors.Join(errs...)
}

// EnvFile 是 launch 方式的 Agent 的 env 文件。
func (s *Service) EnvFile(id string) string {
	a, ok := s.Find(id)
	if !ok {
		return ""
	}
	return s.M.EnvFile(a)
}
