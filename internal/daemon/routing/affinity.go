package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
)

// AffinityFile 是数据目录里亲和记录的文件（state/ 下，读失败时当作空）。
const AffinityFile = "affinity.json"

// 亲和记录保留 24 小时、最多 1 万条；改动后最多 30 秒写一次文件，退出时写完。
var (
	affinityTTL   = 24 * time.Hour
	affinityMax   = 10000
	affinityFlush = 30 * time.Second
)

// SessionHeaders 是客户端自己的会话头（docs/m1/01-plan.md §7.7），按顺序取第一个；首批只放四个
// Agent 用到的，加上给自己的客户端用的 X-Birdie-Session。
var SessionHeaders = []string{"x-claude-code-session-id", "session_id", "x-opencode-session", "x-session-id", "X-Birdie-Session"}

// SessionID 是请求所属的对话：客户端的会话头，没有时用对话开头（system 和第一条用户消息）的哈希。
// 后面每一轮请求都原样带着开头，所以同一个对话得到同一个值。都没有时返回空。
func SessionID(h http.Header, body []byte) string {
	for _, name := range SessionHeaders {
		if v := h.Get(name); v != "" {
			return "h:" + v
		}
	}
	return openingHash(body)
}

// openingHash 取四种协议请求体里的 system 和第一条消息，算哈希。不完整解析请求体。
func openingHash(body []byte) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	h := sha256.New()
	for _, k := range []string{"system", "instructions", "systemInstruction", "system_instruction"} {
		h.Write(m[k])
	}
	first := false
	for _, k := range []string{"messages", "input", "contents"} {
		var arr []json.RawMessage
		if json.Unmarshal(m[k], &arr) == nil {
			for _, el := range arr {
				// 跳过 Chat / Responses 里的 system、developer 消息，取第一条用户消息
				var role struct {
					Role string `json:"role"`
				}
				_ = json.Unmarshal(el, &role)
				if role.Role == "system" || role.Role == "developer" {
					h.Write(el)
					continue
				}
				h.Write(el)
				first = true
				break
			}
		} else if len(m[k]) > 0 {
			h.Write(m[k]) // Responses 的 input 是字符串
			first = true
		}
		if first {
			break
		}
	}
	if !first {
		return ""
	}
	return "b:" + hex.EncodeToString(h.Sum(nil))[:32]
}

// Pin 是一个对话粘住的候选。
type Pin struct {
	Provider string    `json:"provider"`
	KeyID    string    `json:"keyId"`
	Model    string    `json:"model,omitempty"` // 回答的成员（<provider>/<model>）
	At       time.Time `json:"at"`
}

// Affinity 把同一个对话的请求粘在同一个 key 上，保住厂商的 prompt cache。键是调用方 key 的 id
// 加会话标识，不同调用方之间不共享。并发安全。
type Affinity struct {
	path string
	log  *slog.Logger
	now  func() time.Time

	mu    sync.Mutex
	m     map[string]Pin
	dirty bool
}

type affinityFile struct {
	Version int            `json:"version"`
	Pins    map[string]Pin `json:"pins"`
}

// LoadAffinity 读 state/affinity.json；读不出时当作空。
func LoadAffinity(path string, log *slog.Logger) *Affinity {
	a := &Affinity{path: path, log: log, now: time.Now, m: map[string]Pin{}}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("affinity.json not read; starting with none", "err", err)
		}
		return a
	}
	var f affinityFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Warn("affinity.json is not valid; starting with none", "err", err)
		return a
	}
	now := a.now()
	for k, p := range f.Pins {
		if now.Sub(p.At) < affinityTTL {
			a.m[k] = p
		}
	}
	return a
}

func affinityKey(caller, session string) string { return caller + "|" + session }

// Get 返回对话粘住的候选。
func (a *Affinity) Get(caller, session string) (Pin, bool) {
	if session == "" {
		return Pin{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.m[affinityKey(caller, session)]
	if !ok || a.now().Sub(p.At) >= affinityTTL {
		return Pin{}, false
	}
	return p, true
}

// Set 记下对话由哪个候选回答了。
func (a *Affinity) Set(caller, session, provider, keyID, model string) {
	if session == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.m[affinityKey(caller, session)] = Pin{Provider: provider, KeyID: keyID, Model: model, At: a.now().UTC()}
	a.dirty = true
	if len(a.m) > affinityMax {
		a.evict()
	}
}

// evict 去掉最旧的十分之一；调用方持有锁。
func (a *Affinity) evict() {
	type kv struct {
		k  string
		at time.Time
	}
	all := make([]kv, 0, len(a.m))
	for k, p := range a.m {
		all = append(all, kv{k, p.At})
	}
	// 部分选择就够了，这里直接排序：只在超过上限时发生
	sortBy(all, func(x, y kv) bool { return x.at.Before(y.at) })
	for _, e := range all[:len(all)/10+1] {
		delete(a.m, e.k)
	}
}

// Flush 把改动写进文件。
func (a *Affinity) Flush() {
	a.mu.Lock()
	if !a.dirty || a.path == "" {
		a.mu.Unlock()
		return
	}
	f := affinityFile{Version: store.FormatVersion, Pins: make(map[string]Pin, len(a.m))}
	now := a.now()
	for k, p := range a.m {
		if now.Sub(p.At) < affinityTTL {
			f.Pins[k] = p
		}
	}
	a.dirty = false
	a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err == nil {
		err = store.WriteJSON(a.path, f, 0o600, atomicfile.Generational)
		if err != nil {
			a.log.Warn("affinity.json not written", "err", err)
		}
	}
}

// Run 定期写文件，ctx 结束时写最后一次。
func (a *Affinity) Run(ctx context.Context) {
	t := time.NewTicker(affinityFlush)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			a.Flush()
			return
		case <-t.C:
			a.Flush()
		}
	}
}
