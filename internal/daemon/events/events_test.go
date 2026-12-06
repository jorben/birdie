package events

import (
	"testing"
	"time"
)

func recv(t *testing.T, s *Subscription) (string, bool) {
	t.Helper()
	select {
	case ev, ok := <-s.C:
		return ev.Type, ok
	case <-time.After(2 * time.Second):
		t.Fatal("no event")
		return "", false
	}
}

func TestPublishSubscribe(t *testing.T) {
	b := New()
	s := b.Subscribe(0, false)
	defer s.Close()
	b.Publish("a", map[string]int{"x": 1})
	if typ, ok := recv(t, s); !ok || typ != "a" {
		t.Fatalf("%q %v", typ, ok)
	}
}

func TestBacklogAndResync(t *testing.T) {
	b := New()
	b.Publish("a", nil)
	first := b.LastID()
	b.Publish("b", nil)
	b.Publish("c", nil)

	s := b.Subscribe(first, true)
	if s.Resync || len(s.Backlog) != 2 || s.Backlog[0].Type != "b" || s.Backlog[1].Type != "c" {
		t.Fatalf("backlog %+v resync %v", s.Backlog, s.Resync)
	}
	s.Close()

	if s := b.Subscribe(b.LastID(), true); s.Resync || len(s.Backlog) != 0 {
		t.Fatal("up-to-date client got a backlog")
	}
	// 来自上一次进程的 id（比现在的范围大或小）
	for _, id := range []uint64{1, b.LastID() + 100} {
		if s := b.Subscribe(id, true); !s.Resync {
			t.Errorf("id %d: no resync", id)
		}
	}
	// 太旧：已经滚出内存
	for i := 0; i < keep+10; i++ {
		b.Publish("x", nil)
	}
	if s := b.Subscribe(first, true); !s.Resync {
		t.Fatal("evicted id: no resync")
	}
}

func TestSlowSubscriberIsDropped(t *testing.T) {
	b := New()
	s := b.Subscribe(0, false)
	for i := 0; i < subBuffer+1; i++ {
		b.Publish("x", nil)
	}
	n := 0
	for range s.C {
		n++
	}
	if n != subBuffer {
		t.Fatalf("got %d before close, want %d", n, subBuffer)
	}
	s.Close() // 已经被断开，再关不 panic
}

func TestCloseEndsSubscriptions(t *testing.T) {
	b := New()
	s := b.Subscribe(0, false)
	b.Close()
	if _, ok := <-s.C; ok {
		t.Fatal("channel open after Close")
	}
	b.Publish("late", nil)
	if s := b.Subscribe(0, false); s.C == nil {
		t.Fatal("nil channel")
	} else if _, ok := <-s.C; ok {
		t.Fatal("subscription after Close is open")
	}
}
