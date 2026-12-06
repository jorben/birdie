package routing

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// ErrBusy：并发满了，排队满了或等超时了。
var ErrBusy = errors.New("all keys are at their concurrency limit")

// DefaultQueueWait 是 provider 没设 queueWait 时排队的上限。
const DefaultQueueWait = 30 * time.Second

// Limiter 是每个 key 的并发和排队（provider 的 maxConcurrency、queueLimit、queueWait）。
// 没有上限的 key 也计数：smart 策略和 GET /concurrency 要用。并发安全。
type Limiter struct {
	mu   sync.Mutex
	keys map[string]*slot
}

type slot struct {
	inFlight int
	queued   int
	max      int
	wake     chan struct{} // 有空位时关闭并换新
}

// NewLimiter 新建 Limiter。
func NewLimiter() *Limiter { return &Limiter{keys: map[string]*slot{}} }

func (l *Limiter) slot(key string, max int) *slot {
	s := l.keys[key]
	if s == nil {
		s = &slot{wake: make(chan struct{})}
		l.keys[key] = s
	}
	s.max = max
	return s
}

// TryAcquire 不等待地占一个位置；max 为 0 表示不限。成功时返回释放函数。
func (l *Limiter) TryAcquire(key string, max int) (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.slot(key, max)
	if max > 0 && s.inFlight >= max {
		return nil, false
	}
	s.inFlight++
	return l.releaser(key), true
}

// Acquire 排队等一个位置，最多等 wait；排队的已经有 queueLimit 个（0 表示不限）时立即返回 ErrBusy。
func (l *Limiter) Acquire(ctx context.Context, key string, max, queueLimit int, wait time.Duration) (func(), error) {
	if rel, ok := l.TryAcquire(key, max); ok {
		return rel, nil
	}
	l.mu.Lock()
	s := l.slot(key, max)
	if queueLimit > 0 && s.queued >= queueLimit {
		l.mu.Unlock()
		return nil, ErrBusy
	}
	s.queued++
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		s.queued--
		l.mu.Unlock()
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		l.mu.Lock()
		if s.max <= 0 || s.inFlight < s.max {
			s.inFlight++
			l.mu.Unlock()
			return l.releaser(key), nil
		}
		wake := s.wake
		l.mu.Unlock()
		select {
		case <-wake:
		case <-timer.C:
			return nil, ErrBusy
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (l *Limiter) releaser(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			s := l.keys[key]
			s.inFlight--
			close(s.wake)
			s.wake = make(chan struct{})
			l.mu.Unlock()
		})
	}
}

// InFlight 是 key 正在进行的请求数。
func (l *Limiter) InFlight(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.keys[key]; s != nil {
		return s.inFlight
	}
	return 0
}

// Snapshot 是 GET /concurrency 的内容：有请求或在排队的 key。
func (l *Limiter) Snapshot() api.Concurrency {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := api.Concurrency{Keys: []api.KeyLoad{}}
	for k, s := range l.keys {
		out.InFlight += s.inFlight
		out.Queued += s.queued
		if s.inFlight == 0 && s.queued == 0 {
			continue
		}
		provider, keyID, _ := strings.Cut(k, "/")
		out.Keys = append(out.Keys, api.KeyLoad{Key: k, Provider: provider, KeyID: keyID, InFlight: s.inFlight, Queued: s.queued, Max: s.max})
	}
	sort.Slice(out.Keys, func(i, j int) bool { return out.Keys[i].Key < out.Keys[j].Key })
	return out
}

func sortBy[T any](s []T, less func(a, b T) bool) {
	sort.Slice(s, func(i, j int) bool { return less(s[i], s[j]) })
}
