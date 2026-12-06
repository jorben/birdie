package pages

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/locales"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// Backend 是页面访问实例和做后台工作的入口：应用里接到实例层（internal/desktop/app），测试里接到
// 测试用的 birdied。页面的状态只在主线程上读写；网络请求在 Go 里做，结果经 Post 写回再重画
// （docs/m2/01-plan.md §4.1）。
type Backend interface {
	// Client 是本地实例现在的客户端；还没连上过时为 nil
	Client() *client.Client
	// State 是本地实例的连接状态
	State() instances.State
	// Go 在后台 goroutine 上运行 fn
	Go(fn func(ctx context.Context))
	// Post 在主线程上运行 fn，然后重画窗口
	Post(fn func())
}

// online 报告实例在线：离线、未授权、不兼容时页面保留最后的数据，修改按钮不可用（§6.3）。
func online(b Backend) bool {
	return b != nil && b.State().Status == instances.StatusOnline && b.Client() != nil
}

// loader 是一份异步加载的数据：页面打开时拉一次，SSE 说它变了时标成过期（stale），下一帧重新拉；
// 离线时保留上一次的数据。
type loader[T any] struct {
	data    T
	have    bool // 加载成功过
	loading bool
	stale   bool // 要重新拉
	err     error
	gen     int
}

// need 在没加载过或过期、而且没在加载时开始加载。
func (l *loader[T]) need(b Backend, fetch func(ctx context.Context, cl *client.Client) (T, error)) {
	if l.loading || (l.have && !l.stale) || !online(b) {
		return
	}
	cl := b.Client()
	l.loading, l.stale = true, false
	l.gen++
	gen := l.gen
	b.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		v, err := fetch(ctx, cl)
		b.Post(func() {
			if gen != l.gen {
				return
			}
			l.loading = false
			if err != nil {
				l.err = err
				return
			}
			l.data, l.have, l.err = v, true, nil
		})
	})
}

// invalidate 标成过期：下一帧 need 重新拉，拉到之前照旧显示现在的数据。
func (l *loader[T]) invalidate() {
	l.stale = true
	if l.loading {
		l.gen++ // 进行中的结果作废，重新拉
		l.loading = false
	}
}

// action 是一个修改操作的状态：进行中、错误、成功后的提示。
type action struct {
	busy bool
	err  error
	done string // 成功后显示一次的提示
}

// run 在后台执行 fn；完成后在主线程上调用 then（成功时）并重画。
func (a *action) run(b Backend, fn func(ctx context.Context, cl *client.Client) error, then func()) {
	if a.busy || !online(b) {
		return
	}
	cl := b.Client()
	a.busy, a.err, a.done = true, nil, ""
	b.Go(func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		err := fn(ctx, cl)
		b.Post(func() {
			a.busy = false
			a.err = err
			if err == nil && then != nil {
				then()
			}
		})
	})
}

// errorText 是错误给用户看的样子（§6.3）：按 code 说下一步能做什么，message 作为详情。
func errorText(m locales.Messages, locale string, err error) string {
	if err == nil {
		return ""
	}
	var ce *client.Error
	if errors.As(err, &ce) {
		key := "error_" + ce.Code
		if _, _, ok := locales.Catalog.Message(locale, key); ok && validKey(key) {
			msg := locales.Catalog.Format(locale, key, nil)
			if ce.Message != "" {
				return msg + " (" + ce.Message + ")"
			}
			return msg
		}
		return m.ErrorUnknown(ce.Code, ce.Message)
	}
	return m.ErrorOther(err.Error())
}

func validKey(k string) bool {
	return !strings.ContainsAny(k, ".-")
}

// isConflict 报告 err 是 409 revision_conflict（已被另一台设备修改）。
func isConflict(err error) bool { return client.IsCode(err, api.CodeRevisionConflict) }
