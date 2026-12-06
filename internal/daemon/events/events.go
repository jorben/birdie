// Package events 是进程内的事件总线，供管理面的 SSE（GET /api/v1/events）使用。
//
// 内存里保留最近的事件，客户端带 Last-Event-ID 重连时补发；补不上时（太旧、来自上一次进程）
// 返回 resync，客户端重新拉取全部数据（docs/m1/01-plan.md §8.3）。
package events

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// keep 是内存里保留的事件条数；subBuffer 是每个订阅者的缓冲。
const (
	keep      = 512
	subBuffer = 64
)

// Bus 是事件总线。零值不可用，用 New。
type Bus struct {
	mu     sync.Mutex
	next   uint64
	ring   []api.Event
	subs   map[*sub]struct{}
	closed bool
}

type sub struct{ ch chan api.Event }

// New 建一个总线。事件 id 从启动时刻的微秒数开始递增，所以上一次进程的 id 不会落在
// 这一次的范围里，带旧 id 重连的客户端会收到 resync。
func New() *Bus {
	return &Bus{next: uint64(time.Now().UnixMicro()), subs: map[*sub]struct{}{}}
}

// Publish 发布一条事件。data 编码成 JSON；订阅者跟不上（缓冲满）时断开它，客户端重连后补发。
func (b *Bus) Publish(typ string, data any) {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte("null")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.next++
	ev := api.Event{ID: b.next, Type: typ, Data: raw}
	b.ring = append(b.ring, ev)
	if len(b.ring) > keep {
		b.ring = append(b.ring[:0:0], b.ring[len(b.ring)-keep:]...)
	}
	for s := range b.subs {
		select {
		case s.ch <- ev:
		default:
			delete(b.subs, s)
			close(s.ch)
		}
	}
}

// Subscription 是一个订阅。
type Subscription struct {
	// Backlog 是客户端错过、需要先补发的事件。
	Backlog []api.Event
	// Resync 为 true 时补不上，客户端要重新拉取全部数据。
	Resync bool
	// C 收新事件；总线关闭或订阅者跟不上时被关闭。
	C <-chan api.Event

	cancel func()
}

// Close 取消订阅。
func (s *Subscription) Close() { s.cancel() }

// Subscribe 订阅新事件。hasLast 时 lastID 是客户端收到的最后一条事件的 id。
func (b *Bus) Subscribe(lastID uint64, hasLast bool) *Subscription {
	s := &sub{ch: make(chan api.Event, subBuffer)}
	b.mu.Lock()
	defer b.mu.Unlock()
	out := &Subscription{C: s.ch}
	if hasLast && lastID != b.next {
		oldest := b.next - uint64(len(b.ring)) // 第一条还在内存里的事件是 oldest+1
		if lastID < oldest || lastID > b.next {
			out.Resync = true
		} else {
			for _, ev := range b.ring {
				if ev.ID > lastID {
					out.Backlog = append(out.Backlog, ev)
				}
			}
		}
	}
	if b.closed {
		close(s.ch)
	} else {
		b.subs[s] = struct{}{}
	}
	out.cancel = func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[s]; ok {
			delete(b.subs, s)
			close(s.ch)
		}
	}
	return out
}

// Close 关闭总线：所有订阅的 C 被关闭，SSE 连接随之结束（Daemon 退出时调用）。
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for s := range b.subs {
		delete(b.subs, s)
		close(s.ch)
	}
}

// LastID 是最近一条事件的 id。
func (b *Bus) LastID() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.next
}
