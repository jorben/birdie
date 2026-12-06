package plugin

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jorben/birdie/pkg/plugin/decl"
)

func TestPackageOf(t *testing.T) {
	cases := map[string]string{
		"github.com/org/birdie-plugin-codex.init.0":      "github.com/org/birdie-plugin-codex",
		"github.com/org/repo/internal/impl.init.0.func1": "github.com/org/repo/internal/impl",
		"gopkg.in/yaml%2ev3.init":                        "gopkg.in/yaml.v3",
		"github.com/org/repo/v2/plugin.(*T).Register-fm": "github.com/org/repo/v2/plugin",
		"main.init.0": "main",
		"github.com/jorben/birdie/pkg/plugin.TestRegister": "github.com/jorben/birdie/pkg/plugin",
	}
	for in, want := range cases {
		if got := packageOf(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// Register 记下调用者所在的包；id 不合法时注册带上错误，宿主启动时报出来。
func TestRegister(t *testing.T) {
	before := len(Registrations())
	f := func(Host) (Plugin, error) { return nil, nil }
	Register("good-id", f)
	Register("Bad_ID", f)
	Register("group", f)
	Register("nilfactory", nil)
	regs := Registrations()[before:]
	if len(regs) != 4 {
		t.Fatalf("%d registrations", len(regs))
	}
	if regs[0].Err != nil || regs[0].Package != "github.com/jorben/birdie/pkg/plugin" {
		t.Fatalf("%+v", regs[0])
	}
	for _, r := range regs[1:] {
		if r.Err == nil {
			t.Errorf("%q accepted", r.ID)
		}
	}
}

func TestParseCallback(t *testing.T) {
	const state, iss = "st-1", "https://auth.example.com"
	cases := []struct {
		name, in, code, err string
	}{
		{"callback url", "http://localhost:1455/auth/callback?code=abc&state=st-1&iss=https%3A%2F%2Fauth.example.com", "abc", ""},
		{"iss with slash", "http://localhost:1455/cb?code=abc&state=st-1&iss=https%3A%2F%2Fauth.example.com%2F", "abc", ""},
		{"no iss", "  http://localhost:1455/cb?code=abc&state=st-1\n", "abc", ""},
		{"fragment", "https://app.example/cb#code=abc&state=st-1", "abc", ""},
		{"query only", "?code=abc&state=st-1", "abc", ""},
		{"bare query", "code=abc&state=st-1", "abc", ""},
		{"bare code", "abc", "abc", ""},
		{"code#state", "abc#st-1", "abc", ""},
		{"code#wrong", "abc#other", "", decl.ErrStateMismatch},
		{"wrong state", "http://localhost/cb?code=abc&state=other", "", decl.ErrStateMismatch},
		{"missing state", "http://localhost/cb?code=abc", "", decl.ErrStateMismatch},
		{"other issuer", "http://localhost/cb?code=abc&state=st-1&iss=https%3A%2F%2Fevil.example", "", decl.ErrStateMismatch},
		{"vendor error", "http://localhost/cb?error=access_denied&error_description=user+said+no", "", decl.ErrRefused},
		{"no code", "http://localhost/cb?state=st-1", "", decl.ErrInvalidInput},
		{"empty", "  ", "", decl.ErrInvalidInput},
		{"prose", "the code is abc", "", decl.ErrInvalidInput},
	}
	for _, c := range cases {
		cb, err := ParseCallback(c.in, state, iss)
		if CodeOf(err) != c.err || cb.Code != c.code {
			t.Errorf("%s: %+v %v", c.name, cb, err)
		}
	}
	// 不检查 state、iss
	if cb, err := ParseCallback("http://localhost/cb?code=abc&iss=https%3A%2F%2Fanything", "", ""); err != nil || cb.Code != "abc" {
		t.Fatalf("%+v %v", cb, err)
	}
}

func TestErrors(t *testing.T) {
	if CodeOf(fmt.Errorf("wrapped: %w", ErrUnauthorized)) != decl.ErrNeedsReauth {
		t.Fatal("ErrUnauthorized")
	}
	q := QuotaExhausted("weekly", time.Hour)
	var e *Error
	if !errors.As(fmt.Errorf("x: %w", q), &e) || e.Code != decl.ErrQuotaExhausted || e.RetryAfter != time.Hour {
		t.Fatalf("%v", q)
	}
	for err, code := range map[error]string{NeedsReauth("x"): decl.ErrNeedsReauth, Refused("x"): decl.ErrRefused,
		DeviceUnavailable("x"): decl.ErrDeviceUnavailable, AuthExpired("x"): decl.ErrAuthExpired, errors.New("x"): ""} {
		if CodeOf(err) != code {
			t.Errorf("%v: %q", err, CodeOf(err))
		}
	}
}

func TestPKCE(t *testing.T) {
	p := NewPKCE()
	sum := sha256.Sum256([]byte(p.Verifier))
	if len(p.Verifier) < 43 || p.Challenge != base64.RawURLEncoding.EncodeToString(sum[:]) || NewPKCE().Verifier == p.Verifier {
		t.Fatalf("%+v", p)
	}
}

func TestSettings(t *testing.T) {
	s := Settings{"a": "x", "b": true, "n": 2.5, "i": 3}
	if s.String("a") != "x" || !s.Bool("b") || s.Number("n") != 2.5 || s.Number("i") != 3 || s.String("missing") != "" || s.Number("a") != 0 {
		t.Fatal(s)
	}
}
