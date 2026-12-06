package wire

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// 推理状态的封装（docs/m1/01-plan.md §7.8）：客户端协议有位置带回时（Anthropic 的 signature、
// Responses 的 encrypted_content、Gemini 的 thoughtSignature），把上游的状态连同来源一起放进去：
//
//	bd1.<base64url(JSON{"p":上游协议,"v":provider,"d":原始内容})>
//
// 不加密也不签名：内容本来就是上游发给这个客户端的，客户端伪造的状态只会被它自己的请求带给上游，
// 上游会拒绝。来源和这次要发往的上游一致时才还原，否则丢掉，再按上游的要求降级。
const sealPrefix = "bd1."

// Seal 封装推理状态。st 为 nil 时返回空串。
func Seal(st *State) string {
	if st == nil {
		return ""
	}
	return sealPrefix + base64.RawURLEncoding.EncodeToString(mustJSON(st))
}

// Unseal 拆开 Seal 的结果；不是封装过的串时返回 nil。
func Unseal(s string) *State {
	rest, ok := strings.CutPrefix(s, sealPrefix)
	if !ok {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return nil
	}
	var st State
	if json.Unmarshal(b, &st) != nil || st.Proto == "" {
		return nil
	}
	return &st
}

// IsSealed 报告 s 是否是 Seal 的结果。
func IsSealed(s string) bool { return strings.HasPrefix(s, sealPrefix) }

// Memory 给没有位置带回推理状态的客户端协议（Chat Completions）暂存状态：按工具调用的 id 存，
// 下一轮请求里按 id 找回。有条数上限和过期时间；Daemon 重启后丢失，找不回时按 §7.8 第 4 条降级。
type Memory struct {
	mu    sync.Mutex
	items map[string]memItem
	order []string
	max   int
	ttl   time.Duration
	now   func() time.Time
}

type memItem struct {
	parts []Part
	at    time.Time
}

// NewMemory 新建暂存。max 是条数上限，ttl 是过期时间。
func NewMemory(max int, ttl time.Duration) *Memory {
	return &Memory{items: map[string]memItem{}, max: max, ttl: ttl, now: time.Now}
}

// Put 记下工具调用 callID 之前的推理（只记带状态的）。
func (m *Memory) Put(callID string, thinking []Part) {
	if m == nil || callID == "" || len(thinking) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.items[callID]; !ok {
		m.order = append(m.order, callID)
	}
	m.items[callID] = memItem{parts: thinking, at: m.now()}
	for len(m.order) > m.max {
		delete(m.items, m.order[0])
		m.order = m.order[1:]
	}
}

// Get 按工具调用 id 找回推理。
func (m *Memory) Get(callID string) []Part {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	it, ok := m.items[callID]
	if !ok || m.now().Sub(it.at) > m.ttl {
		return nil
	}
	return it.parts
}

// rememberCalls 把回复里每个工具调用之前的推理记进 mem（Chat 客户端用）。
func rememberCalls(mem *Memory, parts []Part) {
	if mem == nil {
		return
	}
	var thinking []Part
	stored := false
	for _, p := range parts {
		switch p.Kind {
		case Thinking:
			if p.State != nil {
				thinking = append(thinking, p)
			}
		case ToolCall:
			if len(thinking) > 0 && !stored {
				mem.Put(p.ID, thinking)
				stored = true
			}
		}
	}
}
