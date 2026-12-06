package outbound

import (
	"net/http"
	"net/http/httptest"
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
	if a.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("direct has a proxy")
	}
	if _, err := Client("ftp://x"); err == nil {
		t.Fatal("bad proxy accepted")
	}
}
