package pages

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/locales"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// fakeBackend 只有状态，没有客户端：用来看横幅。
type fakeBackend struct{ st instances.State }

func (f fakeBackend) Client() *client.Client          { return nil }
func (f fakeBackend) State() instances.State          { return f.st }
func (f fakeBackend) Go(fn func(ctx context.Context)) {}
func (f fakeBackend) Post(fn func())                  {}

// 未授权（401 且没法自己恢复）、需要升级（apiVersion 不一致）、离线都有对应的横幅（§6.3）。
func TestStatusBanners(t *testing.T) {
	cases := []struct {
		st   instances.State
		want string
	}{
		{instances.State{Status: instances.StatusUnauthorized}, "no longer authorized"},
		{instances.State{Status: instances.StatusIncompatible, Info: &api.Info{APIVersion: "0.1"}}, "admin API 0.1, this app needs " + api.Version},
		{instances.State{Status: instances.StatusOffline}, "offline"},
		{instances.State{Status: instances.StatusConnecting}, "Connecting"},
	}
	for _, c := range cases {
		s := &Shell{Page: Providers, Languages: languages, Backend: fakeBackend{c.st}}
		tt := render(t, s, "en", 1, false)
		found := false
		for _, txt := range tt.Texts() {
			if strings.Contains(txt, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no %q: %q", c.st.Status, c.want, tt.Texts())
		}
		// 不在线时修改按钮不可用
		if a, ok := tt.Access("Add provider"); !ok || !a.Disabled {
			t.Errorf("%s: Add provider enabled", c.st.Status)
		}
	}
	_ = ui.Preferences{}
}

// pkg/api 里的每个错误码，两种语言的文案里都有对应的条目（§6.3）。
func TestEveryErrorCodeHasText(t *testing.T) {
	files, _ := filepath.Glob("../../../pkg/api/*.go")
	decl, _ := os.ReadFile("../../../pkg/plugin/decl/decl.go")
	errs := map[string]string{}
	for _, m := range regexp.MustCompile(`(Err[A-Za-z]+)\s*=\s*"([a-z_]+)"`).FindAllStringSubmatch(string(decl), -1) {
		errs["decl."+m[1]] = m[2]
	}
	var codes []string
	re := regexp.MustCompile(`Code[A-Za-z]+\s*=\s*("([a-z_]+)"|decl\.(Err[A-Za-z]+))`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			if m[2] != "" {
				codes = append(codes, m[2])
			} else {
				codes = append(codes, errs["decl."+m[3]])
			}
		}
	}
	if len(codes) < 20 {
		t.Fatalf("found only %d codes: %v", len(codes), codes)
	}
	for _, code := range codes {
		for _, lang := range languages {
			if _, got, ok := locales.Catalog.Message(lang, "error_"+code); !ok || got != lang {
				t.Errorf("no %s text for error code %q", lang, code)
			}
		}
	}
	// errorText 用它
	m := locales.In("zh-Hans")
	if got := errorText(m, "zh-Hans", &client.Error{Code: api.CodeRevisionConflict, Message: "x"}); !strings.Contains(got, "另一台设备") {
		t.Errorf("errorText: %q", got)
	}
	if got := errorText(m, "en", &client.Error{Code: "brand_new", Message: "detail"}); !strings.Contains(got, "brand_new") || !strings.Contains(got, "detail") {
		t.Errorf("unknown code: %q", got)
	}
}
