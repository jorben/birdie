package outbound

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestParseProxy(t *testing.T) {
	for _, ok := range []string{"", "direct", "http://127.0.0.1:7890", "socks5://u:p@host:1080", "https://proxy.example.com"} {
		if _, err := ParseProxy(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"ftp://x:1", "127.0.0.1:7890", "http://"} {
		if _, err := ParseProxy(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("http://user:s3cret@proxy:8080"); got != "http://user:***@proxy:8080" {
		t.Fatalf("%q", got)
	}
	if got := Redact("http://proxy:8080"); got != "http://proxy:8080" {
		t.Fatalf("%q", got)
	}
}

func TestNoProxy(t *testing.T) {
	cases := []struct {
		host, list string
		want       bool
	}{
		{"api.deepseek.com", "deepseek.com", true},
		{"api.deepseek.com", ".deepseek.com", true},
		{"deepseek.com.evil.io", "deepseek.com", false},
		{"10.1.2.3", "10.0.0.0/8", true},
		{"11.1.2.3", "10.0.0.0/8", false},
		{"anything", "*", true},
		{"localhost", "127.0.0.1,localhost:11434", true},
		{"example.org", "", false},
	}
	for _, c := range cases {
		if got := noProxy(c.host, c.list); got != c.want {
			t.Errorf("noProxy(%q, %q) = %v", c.host, c.list, got)
		}
	}
}

func TestAllProxyFallback(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://api.anthropic.com/v1/models", nil)
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:1080")
	u, err := FromEnvironment(req)
	if err != nil || u == nil || u.Host != "127.0.0.1:1080" {
		t.Fatalf("%v %v", u, err)
	}
	t.Setenv("NO_PROXY", "anthropic.com")
	if u, _ := FromEnvironment(req); u != nil {
		t.Fatalf("NO_PROXY ignored: %v", u)
	}
}

func TestClientCached(t *testing.T) {
	a, err := Client("direct")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Client("direct")
	if a != b {
		t.Fatal("not reused")
	}
	if Transport(a).Proxy != nil {
		t.Fatal("direct has a proxy")
	}
	if _, err := Client("ftp://x"); err == nil {
		t.Fatal("bad proxy accepted")
	}
}

// 出站请求带 birdie/<版本> 的 User-Agent；已经设了的（插件按厂商要求设的）不动，也不改调用方的请求。
func TestUserAgent(t *testing.T) {
	got := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got <- r.Header.Get("User-Agent") }))
	defer srv.Close()
	c, err := Client("direct")
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ua := <-got; !strings.HasPrefix(ua, "birdie/") || req.Header.Get("User-Agent") != "" {
		t.Fatalf("%q, caller's request %v", ua, req.Header)
	}
	req, _ = http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("User-Agent", "codex_cli_rs/0.159.0")
	resp, _ = c.Do(req)
	resp.Body.Close()
	if ua := <-got; ua != "codex_cli_rs/0.159.0" {
		t.Fatalf("%q", ua)
	}
}
