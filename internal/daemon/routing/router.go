package routing

import (
	"math"
	"sort"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// 策略（provider 的 routing）。
const (
	Order  = "order"  // 按 key 的列表顺序
	Rotate = "rotate" // 每个请求从下一个 key 开始
	Smart  = "smart"  // 空闲的、最近少失败的、首字快的在前（订阅额度相关的部分是 M3）
)

// Cand 是一个候选：provider 的一个 key（本地模型没有 key 时 KeyID 为空）。
type Cand struct {
	Key      string // <provider>/<key id>，冷却、并发、亲和都按它
	Provider string
	KeyID    string
	KeyName  string
	Index    int // 在候选列表里的位置（smart 都相同时按它）
	Resting  bool
	// Target 是第几个目标（路由组的成员）；Model 是这个目标的规范名，亲和按它粘住同一个成员
	Target int
	Model  string
}

// CandKey 是候选的键。
func CandKey(provider, keyID string) string { return provider + "/" + keyID }

// Router 汇总路由要用的状态。
type Router struct {
	Rests    *Rests
	Affinity *Affinity
	Limiter  *Limiter
	Traces   *Traces

	mu    sync.Mutex
	turn  map[string]int
	stats map[string]*keyStats
	now   func() time.Time
}

type keyStats struct {
	fails float64 // 最近的失败次数，按 10 分钟的半衰期衰减
	at    time.Time
	ttft  float64 // 首字耗时的指数移动平均（毫秒），0 表示还没有
}

// failHalfLife 是 smart 策略里失败次数的半衰期。
const failHalfLife = 10 * time.Minute

// NewRouter 用给定的状态新建 Router。
func NewRouter(rests *Rests, aff *Affinity) *Router {
	return &Router{Rests: rests, Affinity: aff, Limiter: NewLimiter(), Traces: NewTraces(1000),
		turn: map[string]int{}, stats: map[string]*keyStats{}, now: time.Now}
}

// Plan 排候选：先按策略，再把亲和的 key 提到最前（它没在冷却时），冷却中的排到最后。
// kept 报告亲和的 key 是否排在了最前。
func (r *Router) Plan(provider, routing string, cands []Cand, pin *Pin) (out []Cand, kept bool) {
	out = append([]Cand(nil), cands...)
	for i := range out {
		_, out[i].Resting = r.Rests.Resting(out[i].Key)
	}
	switch routing {
	case Rotate:
		if n := len(out); n > 1 {
			r.mu.Lock()
			start := r.turn[provider] % n
			r.turn[provider] = start + 1
			r.mu.Unlock()
			out = append(out[start:], out[:start]...)
		}
	case Smart:
		r.mu.Lock()
		now := r.now()
		score := map[string][3]float64{}
		for _, c := range out {
			s := r.stats[c.Key]
			var fails, ttft float64
			if s != nil {
				fails = s.fails * math.Pow(0.5, float64(now.Sub(s.at))/float64(failHalfLife))
				ttft = s.ttft
			}
			score[c.Key] = [3]float64{float64(r.Limiter.InFlight(c.Key)), math.Round(fails*10) / 10, ttft}
		}
		r.mu.Unlock()
		sort.SliceStable(out, func(i, j int) bool {
			a, b := score[out[i].Key], score[out[j].Key]
			for k := 0; k < 3; k++ {
				if a[k] != b[k] {
					return a[k] < b[k]
				}
			}
			return out[i].Index < out[j].Index
		})
	}
	if pin != nil {
		for i, c := range out {
			if c.KeyID == pin.KeyID && c.Provider == pin.Provider && (pin.Model == "" || pin.Model == c.Model) && !c.Resting {
				out = append([]Cand{c}, append(out[:i:i], out[i+1:]...)...)
				kept = true
				break
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return !out[i].Resting && out[j].Resting })
	return out, kept
}

// Done 记一次尝试的结果（smart 策略用）：成功时带首字耗时。
func (r *Router) Done(key string, ok bool, ttft time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.stats[key]
	if s == nil {
		s = &keyStats{}
		r.stats[key] = s
	}
	now := r.now()
	if !s.at.IsZero() {
		s.fails *= math.Pow(0.5, float64(now.Sub(s.at))/float64(failHalfLife))
	}
	s.at = now
	if !ok {
		s.fails++
		return
	}
	ms := float64(ttft.Milliseconds())
	if s.ttft == 0 {
		s.ttft = ms
	} else {
		s.ttft = 0.8*s.ttft + 0.2*ms
	}
}

// Traces 是最近的路由 trace（环形，内存里）。
type Traces struct {
	mu  sync.Mutex
	buf []api.RouteTrace
	max int
	// OnTrace 在每条 trace 加入后调用（推 SSE），可以为 nil。
	OnTrace func(api.RouteTrace)
}

// NewTraces 新建最多保留 max 条的 Traces。
func NewTraces(max int) *Traces { return &Traces{max: max} }

// Add 加一条。
func (t *Traces) Add(tr api.RouteTrace) {
	t.mu.Lock()
	t.buf = append(t.buf, tr)
	if len(t.buf) > t.max {
		t.buf = append(t.buf[:0:0], t.buf[len(t.buf)-t.max:]...)
	}
	on := t.OnTrace
	t.mu.Unlock()
	if on != nil {
		on(tr)
	}
}

// List 返回最近的 limit 条，新的在前。
func (t *Traces) List(limit int) []api.RouteTrace {
	t.mu.Lock()
	defer t.mu.Unlock()
	if limit <= 0 || limit > len(t.buf) {
		limit = len(t.buf)
	}
	out := make([]api.RouteTrace, 0, limit)
	for i := len(t.buf) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, t.buf[i])
	}
	return out
}
