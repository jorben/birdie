package routing

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
)

// RestsFile 是数据目录里冷却状态的文件（state/ 下，读失败时当作空，§4.3）。
const RestsFile = "rests.json"

// 冷却时长（docs/m1/01-plan.md §7.4 G4；参照 magpie routing.go 的取值）。
var (
	// Ladder：余额不足、认证失败。补了余额、换了 key 之前每次都失败，所以每次冷却完又失败就往上走一级；
	// 成功一次清零
	Ladder = []time.Duration{30 * time.Minute, 2 * time.Hour, 8 * time.Hour, 24 * time.Hour, 72 * time.Hour, 7 * 24 * time.Hour}
	// 限流：上游说了就按它（最多 1 小时），没说时 1 分钟起翻倍，最多 30 分钟；上一次限流冷却结束
	// 超过 30 分钟后重新从 1 分钟算
	rateFirst, rateMost, rateForget = time.Minute, 30 * time.Minute, 30 * time.Minute
	retryAfterMost                  = time.Hour
	// 额度用完：上游说了就按它（最多 1 天），没说时 15 分钟
	quotaRest, quotaMost = 15 * time.Minute, 24 * time.Hour
	// 过载：30 秒，上游说了最多 1 分钟；不上台阶
	overloadRest, overloadMost = 30 * time.Second, time.Minute
	// 5xx、断流：30 秒起翻倍，最多 10 分钟
	serverFirst, serverMost = 30 * time.Second, 10 * time.Minute
	// 结束超过 30 天的记录从文件里删掉（阶梯的位置也就忘了）
	restsKeep = 30 * 24 * time.Hour
)

type restRecord struct {
	api.Rest
	Repeats int `json:"repeats,omitempty"` // 限流、5xx 连续的次数（退避用）
}

// Rests 是各 key 的冷却。冷却中的 key 排在候选的最后，其他都失败时仍会尝试。并发安全。
type Rests struct {
	path string
	log  *slog.Logger
	now  func() time.Time

	mu sync.Mutex
	m  map[string]*restRecord
}

type restsFile struct {
	Version int          `json:"version"`
	Rests   []restRecord `json:"rests"`
}

// LoadRests 读 state/rests.json；读不出时记日志、当作空（state/ 下的文件允许丢失，§4.3）。
func LoadRests(path string, log *slog.Logger) *Rests {
	r := &Rests{path: path, log: log, now: time.Now, m: map[string]*restRecord{}}
	b, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warn("rests.json not read; starting with no rests", "err", err)
		}
		return r
	}
	var f restsFile
	if err := json.Unmarshal(b, &f); err != nil {
		log.Warn("rests.json is not valid; starting with no rests", "err", err)
		return r
	}
	for i := range f.Rests {
		rec := f.Rests[i]
		if rec.Key != "" {
			r.m[rec.Key] = &rec
		}
	}
	return r
}

// save 写文件；调用方持有锁。写失败只记日志：冷却状态丢了不影响服务。
func (r *Rests) save() {
	if r.path == "" {
		return
	}
	now := r.now()
	f := restsFile{Version: store.FormatVersion, Rests: []restRecord{}}
	for _, rec := range r.m {
		if now.Sub(rec.Until) < restsKeep {
			f.Rests = append(f.Rests, *rec)
		}
	}
	sort.Slice(f.Rests, func(i, j int) bool { return f.Rests[i].Key < f.Rests[j].Key })
	if err := os.MkdirAll(filepath.Dir(r.path), 0o700); err != nil {
		r.log.Warn("rests.json not written", "err", err)
		return
	}
	if err := store.WriteJSON(r.path, f, 0o600, atomicfile.Generational); err != nil {
		r.log.Warn("rests.json not written", "err", err)
	}
}

// Resting 报告 key 现在是否在冷却中。
func (r *Rests) Resting(key string) (api.Rest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.m[key]
	if !ok || !r.now().Before(rec.Until) {
		return api.Rest{}, false
	}
	out := rec.Rest
	out.Active = true
	return out, true
}

// Fail 记一次失败，返回这次的冷却。provider、keyID 用于展示。
func (r *Rests) Fail(key, provider, keyID string, f Failure) api.Rest {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now().UTC()
	prev := r.m[key]
	rec := &restRecord{Rest: api.Rest{Key: key, Provider: provider, KeyID: keyID, Why: f.Why, Status: f.Status, Message: truncate(f.Message, 300), Since: now}}
	var d time.Duration
	switch f.Why {
	case WhyAuth, WhyCredit:
		rung := 0
		if prev != nil && (prev.Why == WhyAuth || prev.Why == WhyCredit) {
			rung = prev.Rung
			if !now.Before(prev.Until) {
				rung++ // 上一次冷却结束后又失败：上一级
			}
		}
		rung = min(rung, len(Ladder)-1)
		rec.Rung, d = rung, Ladder[rung]
	case WhyRate:
		if f.RetryAfter > 0 {
			d = min(f.RetryAfter, retryAfterMost)
		} else {
			d = backoff(prev, WhyRate, now, rateFirst, rateMost, rateForget, rec)
		}
	case WhyQuota:
		d = quotaRest
		if f.RetryAfter > 0 {
			d = min(f.RetryAfter, quotaMost)
		}
	case WhyOverloaded:
		d = overloadRest
		if f.RetryAfter > 0 {
			d = min(f.RetryAfter, overloadMost)
		}
	default:
		d = backoff(prev, WhyServer, now, serverFirst, serverMost, serverMost, rec)
	}
	rec.Until = now.Add(d)
	r.m[key] = rec
	r.save()
	out := rec.Rest
	out.Active = true
	return out
}

// backoff：同类失败连续出现时翻倍；上一次冷却结束超过 forget 后从头算。
func backoff(prev *restRecord, why string, now time.Time, first, most, forget time.Duration, rec *restRecord) time.Duration {
	n := 0
	if prev != nil && prev.Why == why && now.Sub(prev.Until) < forget {
		n = prev.Repeats + 1
	}
	rec.Repeats = n
	d := first
	for i := 0; i < n && d < most; i++ {
		d *= 2
	}
	return min(d, most)
}

// Clear 在 key 成功回答后清掉它的冷却和阶梯位置。
func (r *Rests) Clear(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[key]; ok {
		delete(r.m, key)
		r.save()
	}
}

// Remove 是管理 API 的 DELETE /rests/{key}：立即结束冷却（用户补了余额、换了 key）。
func (r *Rests) Remove(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.m[key]; !ok {
		return false
	}
	delete(r.m, key)
	r.save()
	return true
}

// List 返回全部记录（包括已经结束、还记着阶梯位置的），冷却中的在前。
func (r *Rests) List() []api.Rest {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := []api.Rest{}
	for _, rec := range r.m {
		x := rec.Rest
		x.Active = now.Before(rec.Until)
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// SetClock 换时钟（测试用）。
func (r *Rests) SetClock(now func() time.Time) {
	r.mu.Lock()
	r.now = now
	r.mu.Unlock()
}
