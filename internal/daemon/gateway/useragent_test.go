package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jorben/birdie/pkg/api"
)

// Claude Code 访问 Anthropic 协议的上游、Codex 访问 Chat / Responses 协议的上游时转发 Agent 的
// User-Agent；其余情况发 birdie/<版本>；provider 自定义的 User-Agent 优先。
func TestUpstreamUserAgent(t *testing.T) {
	e := newEnv(t)
	const claude, codex = "claude-cli/2.1.337 (external, cli)", "codex_cli_rs/0.174.0 (Mac OS 27.2.1; arm64) Apple_Terminal/455"
	send := func(proto, model string, hdr map[string]string) {
		t.Helper()
		var path string
		switch proto {
		case "chat":
			path = "/v1/chat/completions"
		case "responses":
			path = "/v1/responses"
		case "anthropic":
			path = "/v1/messages"
		}
		req, _ := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(firstRequest(proto, model, false)))
		req.Header.Set("Authorization", "Bearer "+e.key)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s → %s: %d %s", proto, model, resp.StatusCode, b)
		}
	}
	cases := []struct {
		client, model, upstream string
		hdr                     map[string]string
		want                    string // 空表示 birdie/…
	}{
		{"anthropic", "up-anthropic/up-model", "anthropic", map[string]string{"User-Agent": claude}, claude},
		{"anthropic", "up-chat/up-model", "chat", map[string]string{"User-Agent": claude}, ""},
		{"responses", "up-responses/up-model", "responses", map[string]string{"User-Agent": codex}, codex},
		{"responses", "up-chat/up-model", "chat", map[string]string{"User-Agent": codex}, codex},
		{"responses", "up-anthropic/up-model", "anthropic", map[string]string{"User-Agent": codex}, ""},
		{"responses", "up-chat/up-model", "chat", map[string]string{"User-Agent": "my-app/1", "originator": "Codex Desktop"}, "my-app/1"},
		{"chat", "up-chat/up-model", "chat", map[string]string{"User-Agent": "curl/8.7.1"}, ""},
		{"anthropic", "up-anthropic/up-model", "anthropic", map[string]string{"User-Agent": "curl/8.7.1"}, ""},
	}
	for _, c := range cases {
		send(c.client, c.model, c.hdr)
		got := e.up.lastHeader(c.upstream).Get("User-Agent")
		if (c.want == "" && !strings.HasPrefix(got, "birdie/")) || (c.want != "" && got != c.want) {
			t.Errorf("%s (%s) → %s: User-Agent %q, want %q", c.client, c.hdr["User-Agent"], c.upstream, got, c.want)
		}
	}
	// provider 的自定义 header 优先
	p, _ := e.ps.Get("up-anthropic")
	if _, err := e.ps.Update(context.Background(), "up-anthropic", api.ProviderSpec{ID: "up-anthropic", Preset: "custom", Endpoints: p.Endpoints,
		Revision: p.Revision, Keys: []api.ProviderKeySpec{{ID: p.Keys[0].ID}}, Headers: map[string]string{"User-Agent": "relay-says/1"}}); err != nil {
		t.Fatal(err)
	}
	send("anthropic", "up-anthropic/up-model", map[string]string{"User-Agent": claude})
	if got := e.up.lastHeader("anthropic").Get("User-Agent"); got != "relay-says/1" {
		t.Fatalf("provider header: %q", got)
	}
}
