package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

func contextWith(ctx context.Context, c caller) context.Context {
	return context.WithValue(ctx, callerKey{}, c)
}

// events 是 GET /api/v1/events：SSE。带 Last-Event-ID 重连时补发错过的事件，补不上时先发
// resync；每 15 秒一次 ping，同时关掉反向代理的缓冲（D16）。总线关闭（Daemon 退出）时结束。
func (s *Server) events(w http.ResponseWriter, r *http.Request, c caller) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, api.CodeInternal, "streaming unsupported")
		return
	}
	last, hasLast := uint64(0), false
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			last, hasLast = n, true
		} else {
			hasLast, last = true, 0 // 看不懂的 id 按补不上处理
		}
	}
	sub := s.Bus.Subscribe(last, hasLast)
	defer sub.Close()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	if sub.Resync {
		fmt.Fprintf(w, "event: %s\ndata: {}\n\n", api.EventResync)
	}
	for _, ev := range sub.Backlog {
		writeEvent(w, ev)
	}
	flusher.Flush()

	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return // Daemon 退出，或者客户端跟不上被断开；客户端带 Last-Event-ID 重连
			}
			writeEvent(w, ev)
			flusher.Flush()
		case <-ping.C:
			fmt.Fprintf(w, "event: %s\ndata: {}\n\n", api.EventPing)
			flusher.Flush()
		}
	}
}

func writeEvent(w http.ResponseWriter, ev api.Event) {
	fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, ev.Data)
}
