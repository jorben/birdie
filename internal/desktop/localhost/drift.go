package localhost

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/pkg/api"
)

// DriftKind 是漂移的种类（§7.1）。
type DriftKind string

const (
	DriftNone DriftKind = ""
	// DriftUnwired：birdie 写的地址或 key 被删掉了
	DriftUnwired DriftKind = "unwired"
	// DriftReplaced：地址、key 或模型被换成了别的
	DriftReplaced DriftKind = "replaced"
	// DriftUnreachable：目标实例连不上，或者 key 被吊销了
	DriftUnreachable DriftKind = "unreachable"
	// DriftMoved：配置没变，但实例的推理地址变了（本地 Daemon 换了端口），同步会改过去（§7.3）
	DriftMoved DriftKind = "moved"
	// DriftUnknown：配置文件读不出来；读失败当作未知，不当作没有
	DriftUnknown DriftKind = "unknown"
)

// Status 是一个 Agent 现在的接入状态。
type Status struct {
	Connected bool
	Model     string
	Drift     DriftKind
	// Keys 是漂移涉及的键（给界面看，不含值）
	Keys []string
	Err  error
	// ModelMissing：主模型已经不在实例上（provider 被删、模型下线），让用户重新选，不自动换（§7.3）
	ModelMissing bool
	// LastUsedAt 是签发的 key 最近一次请求的时间（零值表示还没有请求，§7.3“接入有没有生效”）
	LastUsedAt time.Time
	Launch     []string
}

// Check 是 Agent a 的接入状态。inst 为 nil 表示实例连不上；info、list、keys 是调用方刚取到的
// （Agent 页一次刷新所有 Agent，共用一份）。
func (m *Manager) Check(a *agentdecl.Agent, inst bool, info *api.Info, list []api.Model, keys []api.Key) Status {
	rec, err := m.Applied(a.ID())
	if err != nil {
		return Status{Drift: DriftUnknown, Err: err}
	}
	if rec == nil {
		return Status{}
	}
	st := Status{Connected: true, Model: rec.Model, Launch: rec.Launch}
	files, err := a.Files(m.Env)
	if err != nil {
		return Status{Connected: true, Model: rec.Model, Drift: DriftUnknown, Err: err}
	}
	for i, f := range a.Decl.Files {
		fa := rec.file(files[i])
		for _, fl := range f.Fields {
			if fl.Kind != "endpoint" && fl.Kind != "secret" && fl.Kind != "model" {
				continue
			}
			want := ""
			if fa != nil {
				want = fa.Fields[fl.Key]
			}
			if want == "" {
				continue // 这个键不是 birdie 写的（声明在接入之后加了字段）
			}
			raw, ok, err := agentdecl.Read(files[i], f.Format, fl.Key)
			if err != nil {
				var ue *agentdecl.ErrUnreadable
				if errors.As(err, &ue) {
					st.Drift, st.Err = DriftUnknown, err
					return st
				}
				st.Drift, st.Err = DriftUnknown, err
				return st
			}
			got := ""
			if ok {
				if fl.Kind == "secret" {
					got = secretHash(raw)
				} else {
					got = agentdecl.Canonical(raw)
				}
			}
			switch {
			case !ok && (fl.Kind == "endpoint" || fl.Kind == "secret"):
				st.Drift = DriftUnwired
				st.Keys = append(st.Keys, fl.Key)
			case got != want:
				if st.Drift != DriftUnwired {
					st.Drift = DriftReplaced
				}
				st.Keys = append(st.Keys, fl.Key)
			}
		}
	}
	if st.Drift != DriftNone {
		return st
	}
	if !inst || info == nil {
		st.Drift = DriftUnreachable
		return st
	}
	if keys != nil {
		i := slices.IndexFunc(keys, func(k api.Key) bool { return k.ID == rec.KeyID })
		if i < 0 {
			st.Drift = DriftUnreachable
			return st
		}
		st.LastUsedAt = keys[i].LastUsedAt
	}
	if info.InferenceURL != rec.InferenceURL {
		st.Drift = DriftMoved
	}
	if list != nil && !slices.ContainsFunc(list, func(x api.Model) bool { return x.ID == rec.Model }) {
		st.ModelMissing = true
	}
	return st
}

// SyncEndpoint 在推理地址变了（moved）时把已接入的 Agent 的地址改到新的，key 和模型不动（§7.3）。
// 地址没变时什么都不做，返回 false。
func (m *Manager) SyncEndpoint(ctx context.Context, inst Instance, a *agentdecl.Agent) (bool, error) {
	m.op.Lock()
	defer m.op.Unlock()
	applieds, err := m.st.applieds()
	if err != nil {
		return false, err
	}
	rec := applieds[a.ID()]
	if rec == nil {
		return false, ErrNotConnected
	}
	info, err := inst.Info(ctx)
	if err != nil {
		return false, err
	}
	if info.InferenceURL == rec.InferenceURL {
		return false, nil
	}
	if err := m.checkInference(ctx, info); err != nil {
		return false, err
	}
	v := agentdecl.Vars{Origin: info.InferenceURL, Model: rec.Model, InstanceName: m.InstanceName}
	plan, err := agentdecl.Plan(m.Env, a, v, "endpoint")
	if err != nil {
		return false, err
	}
	if err := m.write(plan, rec); err != nil {
		return false, err
	}
	rec.InferenceURL, rec.DaemonID = info.InferenceURL, info.InstanceID
	if a.Decl.Connect == "launch" {
		files, _ := a.Files(m.Env)
		if rec.Launch, err = agentdecl.RenderLaunch(a.Decl, v, files); err != nil {
			return false, err
		}
	}
	applieds[a.ID()] = rec
	if err := m.st.saveApplied(applieds); err != nil {
		return false, err
	}
	m.Log.Info("agent endpoint moved", "agent", a.ID(), "to", info.InferenceURL)
	return true, nil
}

// SyncModels 在实例的模型列表变了（SSE config.changed）时重新生成写在 Agent 配置里的模型列表
// （modelList 字段和生成器），applied 跟着更新，不算漂移（§7.3）。内容没变时不写，返回 false。
func (m *Manager) SyncModels(ctx context.Context, inst Instance, a *agentdecl.Agent) (bool, error) {
	m.op.Lock()
	defer m.op.Unlock()
	applieds, err := m.st.applieds()
	if err != nil {
		return false, err
	}
	rec := applieds[a.ID()]
	if rec == nil {
		return false, ErrNotConnected
	}
	list, err := inst.Models(ctx)
	if err != nil {
		return false, err
	}
	v := agentdecl.Vars{Origin: rec.InferenceURL, Model: rec.Model, InstanceName: m.InstanceName, Models: models(list)}
	plan, err := agentdecl.Plan(m.Env, a, v, "modelList")
	if err != nil || len(plan) == 0 {
		return false, err
	}
	changed := false
	for _, w := range plan {
		fa := rec.file(w.Path)
		for _, f := range w.Fields {
			if fa == nil || fa.Fields[f.Key] != agentdecl.Canonical(f.Value) {
				changed = true
			}
		}
	}
	if !changed {
		return false, nil
	}
	stashes, err := m.st.stashes()
	if err != nil {
		return false, err
	}
	if err := m.capture(stashes, a.ID(), plan); err != nil {
		return false, err
	}
	if err := m.st.saveStash(stashes); err != nil {
		return false, err
	}
	if err := m.write(plan, rec); err != nil {
		return false, err
	}
	applieds[a.ID()] = rec
	if err := m.st.saveApplied(applieds); err != nil {
		return false, err
	}
	m.Log.Info("agent model list synced", "agent", a.ID(), "models", len(list))
	return true, nil
}
