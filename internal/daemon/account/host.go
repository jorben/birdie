package account

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
)

// host 是交给一个插件的 plugin.Host。
type host struct {
	m   *Manager
	id  string
	dir string
	log *slog.Logger
}

func (h *host) DataDir() string          { return h.dir }
func (h *host) Logger() *slog.Logger     { return h.log }
func (h *host) HTTPClient() *http.Client { return h.m.o.HTTPClient() }

// Settings 只给这个插件自己的账号。
func (h *host) Settings(account string) plugin.Settings {
	h.m.mu.Lock()
	i := h.m.findAccount(account)
	mine := i >= 0 && h.m.accounts[i].Plugin == h.id
	h.m.mu.Unlock()
	if !mine {
		return plugin.Settings{}
	}
	return h.m.settings(account)
}

func (h *host) Progress(account string, p decl.Progress) {
	h.m.o.Publish(api.EventPluginProgress, api.PluginProgress{Plugin: h.id, Account: account, Progress: p})
}

// newRedactingLogger 是插件的日志：带 plugin=<id>，过滤凭证（D16）。
func newRedactingLogger(base *slog.Logger, id string) *slog.Logger {
	return slog.New(&redactHandler{h: base.Handler()}).With("plugin", id)
}

// secretKeys 是值一律打码的属性名片段。
var secretKeys = []string{"token", "secret", "password", "passwd", "authorization", "cookie", "credential", "apikey", "api_key", "verifier", "code"}

// secretValues 是字符串里要打码的片段：Bearer 凭证、JWT、常见的 key 前缀。
var secretValues = regexp.MustCompile(`(?i)(bearer\s+)[^\s"']+|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*|\b(sk|rt|at|bk)-[A-Za-z0-9_-]{8,}`)

type redactHandler struct{ h slog.Handler }

func (r *redactHandler) Enabled(ctx context.Context, l slog.Level) bool { return r.h.Enabled(ctx, l) }

func (r *redactHandler) Handle(ctx context.Context, rec slog.Record) error {
	out := slog.NewRecord(rec.Time, rec.Level, redactString(rec.Message), rec.PC)
	rec.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(redactAttr(a))
		return true
	})
	return r.h.Handle(ctx, out)
}

func (r *redactHandler) WithAttrs(as []slog.Attr) slog.Handler {
	red := make([]slog.Attr, len(as))
	for i, a := range as {
		red[i] = redactAttr(a)
	}
	return &redactHandler{h: r.h.WithAttrs(red)}
}

func (r *redactHandler) WithGroup(name string) slog.Handler {
	return &redactHandler{h: r.h.WithGroup(name)}
}

func redactAttr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	key := strings.ToLower(a.Key)
	for _, s := range secretKeys {
		if strings.Contains(key, s) && v.Kind() != slog.KindGroup {
			return slog.String(a.Key, "[redacted]")
		}
	}
	switch v.Kind() {
	case slog.KindGroup:
		as := v.Group()
		red := make([]any, len(as))
		for i, x := range as {
			red[i] = redactAttr(x)
		}
		return slog.Group(a.Key, red...)
	case slog.KindString:
		return slog.String(a.Key, redactString(v.String()))
	case slog.KindAny:
		if err, ok := v.Any().(error); ok {
			return slog.String(a.Key, redactString(err.Error()))
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}

func redactString(s string) string {
	return secretValues.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(strings.ToLower(m), "bearer") {
			return m[:7] + "[redacted]"
		}
		return "[redacted]"
	})
}
