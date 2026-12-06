// Package localhost 是本地 Agent 管理（docs/m2/01-plan.md §7）：接入、换模型、漂移、断开、同步。
// 每个 Agent 是一份声明（internal/desktop/agentdecl），这里只管机制，一律经声明引擎读写文件：
//
//   - stash：接入前把要改的键的原值和整份文件的快照存进 stash.json（0600），断开时按它还原，不靠猜；
//   - applied：记下写进去的值（密钥只记哈希）和最后一次写完时文件的哈希，用来检测漂移，也用来判断
//     断开时能不能逐字节放回快照（§7.1）。
//
// 移植自 magpie internal/agent 的机制（agent.go、applied.go、stash.go），Agent 专属的代码换成声明。
package localhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
	"github.com/jorben/birdie/pkg/edit"
)

// Instance 是接入用到的管理 API（*client.Client 满足它）。
type Instance interface {
	Info(ctx context.Context) (api.Info, error)
	Models(ctx context.Context) ([]api.Model, error)
	Keys(ctx context.Context) ([]api.Key, error)
	IssueKey(ctx context.Context, req api.KeyCreate) (api.KeySecret, error)
	RevokeKey(ctx context.Context, id string) (api.Key, error)
	RevokeKeysByName(ctx context.Context, name, keep string) ([]api.Key, error)
}

// Manager 管理本机的 Agent。方法可以在任何 goroutine 上调用（会访问网络和文件，不要在主线程上）；
// 同一时刻只做一个操作。
type Manager struct {
	Env agentdecl.Env
	// KeySuffix 加在签发的 key 名后面：dev 构建是 -dev（D33）
	KeySuffix string
	// InstanceID 是本地实例在 instances.json 里的 id（M2 只有它）
	InstanceID string
	// InstanceName 是 {{instanceName}}
	InstanceName string
	Log          *slog.Logger
	// HTTP 用于请求推理地址的 /healthz；nil 时用 http.DefaultClient
	HTTP *http.Client

	st state
	op sync.Mutex
}

// New 建一个 Manager，状态文件在 dir（桌面端数据目录下的 agents/）。
func New(env agentdecl.Env, dir string) *Manager {
	return &Manager{
		Env: env,
		st:  state{stashPath: filepath.Join(dir, "stash.json"), appliedPath: filepath.Join(dir, "applied.json")},
		Log: slog.Default(),
	}
}

// Notice 是改完配置之后要提示的。
type Notice string

const (
	NoticeNone    Notice = ""
	NoticeRestart Notice = "restart"
)

func notice(a *agentdecl.Agent) Notice {
	if a.Decl.Notice == "restart" {
		return NoticeRestart
	}
	return NoticeNone
}

// ErrNotConnected：这个 Agent 没有经 birdie 接入（没有 applied 记录）。
var ErrNotConnected = errors.New("the agent is not connected through birdie")

// ErrUnknownModel：要用的模型不在实例上（模型列表实时取，不缓存，D10）。
var ErrUnknownModel = errors.New("the model is not served by the instance")

// ErrInstanceMismatch：推理地址上应答的不是这个管理面的 Daemon（D36）。
var ErrInstanceMismatch = errors.New("the inference address answers for another instance")

func (m *Manager) httpClient() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

// checkInference 是 §7.3 第 1 步：推理地址有值，它的 /healthz 返回的 instanceId 和管理面一致。
func (m *Manager) checkInference(ctx context.Context, info api.Info) error {
	if info.InferenceURL == "" {
		return errors.New("the instance reports no inference address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(info.InferenceURL, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := m.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("inference address %s: %w", info.InferenceURL, err)
	}
	defer resp.Body.Close()
	var h api.Health
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil || resp.StatusCode != http.StatusOK {
		return fmt.Errorf("inference address %s: /healthz %s", info.InferenceURL, resp.Status)
	}
	if h.InstanceID != info.InstanceID {
		return ErrInstanceMismatch
	}
	return nil
}

// models 把实例的模型列表转成模板变量。
func models(list []api.Model) []agentdecl.Model {
	out := make([]agentdecl.Model, 0, len(list))
	for _, x := range list {
		out = append(out, agentdecl.Model{ID: x.ID, Name: x.Name, Context: x.Context, MaxOutput: x.MaxOutput, Efforts: x.Efforts})
	}
	return out
}

// Result 是接入、换模型的结果。
type Result struct {
	Notice Notice
	// Launch 是 launch 方式的启动命令（每个元素一个参数）
	Launch []string
	KeyID  string
}

// Connect 把 Agent a 接到实例上，用模型 model（§7.3）。已经接入的重新接入：stash 保留第一次接入前的样子。
func (m *Manager) Connect(ctx context.Context, inst Instance, a *agentdecl.Agent, model string) (Result, error) {
	m.op.Lock()
	defer m.op.Unlock()
	if !a.Confirmed {
		return Result{}, errors.New("this agent declaration has not been confirmed")
	}
	info, err := inst.Info(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := m.checkInference(ctx, info); err != nil {
		return Result{}, err
	}
	list, err := inst.Models(ctx)
	if err != nil {
		return Result{}, err
	}
	if !slices.ContainsFunc(list, func(x api.Model) bool { return x.ID == model }) {
		return Result{}, fmt.Errorf("%w: %s", ErrUnknownModel, model)
	}
	stashes, err := m.st.stashes()
	if err != nil {
		return Result{}, err
	}
	applieds, err := m.st.applieds()
	if err != nil {
		return Result{}, err
	}
	name := a.KeyName(m.KeySuffix)
	key, err := inst.IssueKey(ctx, api.KeyCreate{Name: name})
	if err != nil {
		return Result{}, fmt.Errorf("issue an API key: %w", err)
	}
	revoke := func() {
		if _, err := inst.RevokeKey(context.WithoutCancel(ctx), key.ID); err != nil {
			m.Log.Warn("revoke the new API key after a failed connect", "agent", a.ID(), "key", key.Prefix, "err", err)
		}
	}
	v := agentdecl.Vars{Origin: info.InferenceURL, APIKey: key.Secret, Model: model, InstanceName: m.InstanceName, Models: models(list)}
	plan, err := agentdecl.Plan(m.Env, a, v)
	if err != nil {
		revoke()
		return Result{}, err
	}
	_, hadStash := stashes[a.ID()]
	if err := m.capture(stashes, a.ID(), plan); err != nil {
		revoke()
		return Result{}, err
	}
	if err := m.st.saveStash(stashes); err != nil {
		revoke()
		return Result{}, err
	}
	rec := &Applied{At: time.Now().UTC(), InstanceID: m.InstanceID, DaemonID: info.InstanceID, InferenceURL: info.InferenceURL,
		KeyID: key.ID, KeyName: name, Model: model}
	if err := m.write(plan, rec); err != nil {
		revoke()
		if !hadStash {
			delete(stashes, a.ID())
			_ = m.st.saveStash(stashes)
		}
		return Result{}, err
	}
	res := Result{Notice: notice(a), KeyID: key.ID}
	if a.Decl.Connect == "launch" {
		files, _ := a.Files(m.Env)
		if res.Launch, err = agentdecl.RenderLaunch(a.Decl, v, files); err != nil {
			return Result{}, err
		}
		rec.Launch = res.Launch
	}
	applieds[a.ID()] = rec
	if err := m.st.saveApplied(applieds); err != nil {
		return Result{}, err
	}
	// 第 6 步：同名的旧 key 和重装留下的孤儿 key 清掉
	if _, err := inst.RevokeKeysByName(ctx, name, key.ID); err != nil {
		m.Log.Warn("revoke old API keys of the agent", "agent", a.ID(), "err", err)
	}
	m.Log.Info("agent connected", "agent", a.ID(), "model", model, "key", key.Prefix, "files", len(plan))
	return res, nil
}

// capture 把 plan 要动的文件和键接入前的样子补进 stash：已经存过的文件和键不动（stash 记的是第一次接入前的）。
func (m *Manager) capture(stashes map[string]*AgentStash, id string, plan []agentdecl.FileWrite) error {
	st := stashes[id]
	if st == nil {
		st = &AgentStash{}
	}
	for _, w := range plan {
		if err := agentdecl.Valid(w.Path, w.Format); err != nil {
			return err
		}
		fs := st.file(w.Path)
		if fs == nil {
			b, err := os.ReadFile(w.Path)
			switch {
			case errors.Is(err, os.ErrNotExist):
				st.Files = append(st.Files, FileStash{Path: w.Path, Format: w.Format, Owned: w.Owned, Keys: map[string]Original{}})
			case err != nil:
				return err
			default:
				st.Files = append(st.Files, FileStash{Path: w.Path, Format: w.Format, Owned: w.Owned, Existed: true, Snapshot: b, Keys: map[string]Original{}})
			}
			fs = &st.Files[len(st.Files)-1]
		}
		for _, f := range w.Fields {
			if _, ok := fs.Keys[f.Key]; ok {
				continue
			}
			raw, ok, err := agentdecl.Read(w.Path, w.Format, f.Key)
			if err != nil {
				return err
			}
			o := Original{Present: ok, Value: raw}
			if !ok {
				if o.Prune, err = agentdecl.MissingAncestor(w.Path, w.Format, f.Key); err != nil {
					return err
				}
			}
			fs.Keys[f.Key] = o
		}
	}
	stashes[id] = st
	return nil
}

// write 写 plan（全部文件一起：中途失败时每个文件都回到原样），并把写进去的值记进 rec。
func (m *Manager) write(plan []agentdecl.FileWrite, rec *Applied) error {
	var paths []string
	for _, w := range plan {
		paths = append(paths, w.Path)
	}
	err := edit.Atomically(func() error {
		for _, w := range plan {
			// 写之前再查一次路径：Plan 之后环境或链接可能变了
			if err := m.Env.Check(w.Path, true); err != nil {
				return err
			}
			if err := agentdecl.Write(w.Path, w.Format, w.Owned, w.KVs()); err != nil {
				return err
			}
		}
		return nil
	}, paths...)
	if err != nil {
		return err
	}
	for _, w := range plan {
		fa := rec.file(w.Path)
		if fa == nil {
			rec.Files = append(rec.Files, FileApplied{Path: w.Path, Fields: map[string]string{}})
			fa = &rec.Files[len(rec.Files)-1]
		}
		for _, f := range w.Fields {
			if f.Kind == "secret" {
				fa.Fields[f.Key] = secretHash(f.Value)
			} else {
				fa.Fields[f.Key] = agentdecl.Canonical(f.Value)
			}
		}
	}
	return m.rehash(rec)
}

// rehash 记下每个文件现在的哈希（birdie 刚写完）。
func (m *Manager) rehash(rec *Applied) error {
	for i := range rec.Files {
		h, err := fileHash(rec.Files[i].Path)
		if err != nil {
			return err
		}
		rec.Files[i].Written = h
	}
	return nil
}

// ChangeModel 只改模型字段（主模型和跟随它的），不换 key（§7.3）。
func (m *Manager) ChangeModel(ctx context.Context, inst Instance, a *agentdecl.Agent, model string) (Result, error) {
	m.op.Lock()
	defer m.op.Unlock()
	applieds, err := m.st.applieds()
	if err != nil {
		return Result{}, err
	}
	rec := applieds[a.ID()]
	if rec == nil {
		return Result{}, ErrNotConnected
	}
	list, err := inst.Models(ctx)
	if err != nil {
		return Result{}, err
	}
	if !slices.ContainsFunc(list, func(x api.Model) bool { return x.ID == model }) {
		return Result{}, fmt.Errorf("%w: %s", ErrUnknownModel, model)
	}
	v := agentdecl.Vars{Origin: rec.InferenceURL, Model: model, InstanceName: m.InstanceName, Models: models(list)}
	plan, err := agentdecl.Plan(m.Env, a, v, "model")
	if err != nil {
		return Result{}, err
	}
	stashes, err := m.st.stashes()
	if err != nil {
		return Result{}, err
	}
	if err := m.capture(stashes, a.ID(), plan); err != nil {
		return Result{}, err
	}
	if err := m.st.saveStash(stashes); err != nil {
		return Result{}, err
	}
	if err := m.write(plan, rec); err != nil {
		return Result{}, err
	}
	rec.Model, rec.At = model, time.Now().UTC()
	res := Result{Notice: notice(a), KeyID: rec.KeyID}
	if a.Decl.Connect == "launch" {
		files, _ := a.Files(m.Env)
		if res.Launch, err = agentdecl.RenderLaunch(a.Decl, v, files); err != nil {
			return Result{}, err
		}
		rec.Launch = res.Launch
	}
	applieds[a.ID()] = rec
	if err := m.st.saveApplied(applieds); err != nil {
		return Result{}, err
	}
	m.Log.Info("agent model changed", "agent", a.ID(), "model", model)
	return res, nil
}

// DisconnectResult 是断开的结果。
type DisconnectResult struct {
	Notice Notice
	// Restored：每个文件逐字节放回了接入前的样子（期间没有别的东西改过它们）
	Restored bool
	// KeyNotRevoked 不为空时，签发的 key 没能吊销（Daemon 离线）：提示用户之后到 API Key 页删掉这个名字
	KeyNotRevoked string
}

// Disconnect 按 §7.1 的规则还原 Agent 的配置，再吊销 key。inst 为 nil 时（实例连不上）只还原配置。
func (m *Manager) Disconnect(ctx context.Context, inst Instance, a *agentdecl.Agent) (DisconnectResult, error) {
	m.op.Lock()
	defer m.op.Unlock()
	stashes, err := m.st.stashes()
	if err != nil {
		return DisconnectResult{}, err
	}
	applieds, err := m.st.applieds()
	if err != nil {
		return DisconnectResult{}, err
	}
	rec, st := applieds[a.ID()], stashes[a.ID()]
	if rec == nil && st == nil {
		return DisconnectResult{}, ErrNotConnected
	}
	res := DisconnectResult{Notice: notice(a), Restored: true}
	if st != nil {
		var paths []string
		for _, f := range st.Files {
			paths = append(paths, f.Path)
		}
		err := edit.Atomically(func() error {
			for _, f := range st.Files {
				exact, err := m.restoreFile(f, rec)
				if err != nil {
					return fmt.Errorf("%s: %w", f.Path, err)
				}
				if !exact {
					res.Restored = false
				}
			}
			return nil
		}, paths...)
		if err != nil {
			return DisconnectResult{}, err
		}
	}
	if rec != nil && rec.KeyID != "" {
		revoked := false
		if inst != nil {
			if _, err := inst.RevokeKey(ctx, rec.KeyID); err == nil || isNotFound(err) {
				revoked = true
			} else {
				m.Log.Warn("revoke the agent's API key", "agent", a.ID(), "err", err)
			}
		}
		if !revoked {
			res.KeyNotRevoked = rec.KeyName
		}
	}
	delete(stashes, a.ID())
	delete(applieds, a.ID())
	if err := m.st.saveStash(stashes); err != nil {
		return res, err
	}
	if err := m.st.saveApplied(applieds); err != nil {
		return res, err
	}
	m.Log.Info("agent disconnected", "agent", a.ID(), "exact", res.Restored, "keyRevoked", res.KeyNotRevoked == "")
	return res, nil
}

func isNotFound(err error) bool { return client.IsCode(err, api.CodeNotFound) }

// restoreFile 还原一个文件（§7.1）。文件此刻还是 birdie 最后一次写完的样子：放回快照，接入前不存在的删掉，
// 结果逐字节等于接入前，返回 true。被别的东西改过：只把 birdie 写的键按 stash 改回去，其余改动保留，
// 文件不删，返回 false。birdie 独占的文件（owned）一律删掉。
func (m *Manager) restoreFile(f FileStash, rec *Applied) (bool, error) {
	if err := m.Env.Check(f.Path, true); err != nil {
		return false, err
	}
	now, err := fileHash(f.Path)
	if err != nil {
		return false, err
	}
	var written string
	if rec != nil {
		if fa := rec.file(f.Path); fa != nil {
			written = fa.Written
		}
	}
	if f.Owned && !f.Existed {
		if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
		return now == written || now == "absent", nil
	}
	if written != "" && now == written {
		if !f.Existed {
			if err := os.Remove(f.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false, err
			}
			return true, nil
		}
		return true, edit.WriteAtomic(f.Path, f.Snapshot)
	}
	if now == "absent" {
		return false, nil // 被删掉了：没有 birdie 的键要去掉，也不把它建回来
	}
	var kvs []agentdecl.KV
	keys := make([]string, 0, len(f.Keys))
	for k := range f.Keys {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		o := f.Keys[k]
		if o.Present {
			kvs = append(kvs, agentdecl.KV{Key: k, Value: o.Value})
		} else {
			kvs = append(kvs, agentdecl.KV{Key: k, Prune: o.Prune})
		}
	}
	return false, agentdecl.Write(f.Path, f.Format, f.Owned, kvs)
}

// Applied 是 Agent 的接入记录；没接入时为 nil。
func (m *Manager) Applied(id string) (*Applied, error) {
	applieds, err := m.st.applieds()
	if err != nil {
		return nil, err
	}
	return applieds[id], nil
}

// StashReadable 报告 stash 能不能读：读不出来时 Agent 页显示错误，不允许断开（§4.3）。
func (m *Manager) StashReadable() error {
	if _, err := m.st.stashes(); err != nil {
		return err
	}
	_, err := m.st.applieds()
	return err
}
