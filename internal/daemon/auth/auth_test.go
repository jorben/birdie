package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/internal/x/lastgood"
	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func load(t *testing.T, dir string, env *config.Header) *Auth {
	t.Helper()
	a, err := Load(dir, env)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func header(name, value string) http.Header {
	h := http.Header{}
	h.Set(name, value)
	return h
}

func TestAdminHeaderStoresOnlyHash(t *testing.T) {
	dir := t.TempDir()
	a := load(t, dir, nil)
	g, value, err := a.Headers.Add("laptop", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(value) != 43 || !strings.HasPrefix(g.ID, "ah_") || g.Header != config.DefaultAdminHeader {
		t.Fatalf("%+v %q", g, value)
	}
	for _, f := range []string{AdminHeadersFile, AdminHeadersFile + ".bak"} {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), value) {
			t.Fatalf("%s holds the plaintext", f)
		}
	}
	// 重新加载后仍然能校验
	a = load(t, dir, nil)
	if got, ok := a.Headers.Verify(header("x-birdie-admin-key", value)); !ok || got.ID != g.ID {
		t.Fatalf("verify after reload: %+v %v", got, ok)
	}
}

func TestVerify(t *testing.T) {
	a := load(t, t.TempDir(), &config.Header{Name: "X-Ops", Value: "ops-value-0123456789"})
	g, value, _ := a.Headers.Add("laptop", "X-Custom-Admin")
	cases := []struct {
		h    http.Header
		want string
	}{
		{header("X-Custom-Admin", value), g.ID},
		{header("x-custom-admin", value), g.ID}, // header 名不区分大小写
		{header("X-Birdie-Admin-Key", value), ""},
		{header("X-Custom-Admin", value+"x"), ""},
		{header("X-Ops", "ops-value-0123456789"), EnvGroup},
		{http.Header{}, ""},
	}
	for i, c := range cases {
		got, ok := a.Headers.Verify(c.h)
		if (c.want != "") != ok || got.ID != c.want {
			t.Errorf("case %d: %+v %v, want %q", i, got, ok, c.want)
		}
	}
}

func TestAddRotateRemove(t *testing.T) {
	a := load(t, t.TempDir(), &config.Header{Name: "X-Ops", Value: "ops-value-0123456789"})
	g, v1, _ := a.Headers.Add("laptop", "")
	if _, _, err := a.Headers.Add("LAPTOP", ""); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate name (case-insensitive): %v", err)
	}
	for _, bad := range []string{"", "env", "a/b", "tab\there", strings.Repeat("x", 65)} {
		if _, _, err := a.Headers.Add(bad, ""); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, _, err := a.Headers.Add("中文 设备", ""); err != nil {
		t.Errorf("Chinese name rejected: %v", err)
	}
	g2, v2, err := a.Headers.Rotate("laptop")
	if err != nil || g2.ID != g.ID || v2 == v1 {
		t.Fatalf("rotate: %+v %v", g2, err)
	}
	if _, ok := a.Headers.Verify(header(g.Header, v1)); ok {
		t.Fatal("old value still works after rotate")
	}
	if _, ok := a.Headers.Verify(header(g.Header, v2)); !ok {
		t.Fatal("new value doesn't work")
	}
	if _, _, err := a.Headers.Rotate("env"); !errors.Is(err, ErrEnvGroup) {
		t.Fatalf("rotate env: %v", err)
	}
	if _, _, err := a.RemoveHeader("env", false, ""); !errors.Is(err, ErrEnvGroup) {
		t.Fatalf("remove env: %v", err)
	}
	if _, _, err := a.RemoveHeader("laptop", false, g.ID); !errors.Is(err, ErrSelfRemoval) {
		t.Fatalf("self removal: %v", err)
	}
	if _, _, err := a.RemoveHeader("laptop", false, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Headers.Verify(header(g.Header, v2)); ok {
		t.Fatal("removed group still verifies")
	}
	if _, _, err := a.RemoveHeader("laptop", false, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
}

func TestKeysIssueVerifyRevokeByName(t *testing.T) {
	dir := t.TempDir()
	a := load(t, dir, nil)
	old, oldPlain, err := a.Keys.Issue("ah_one", "claude-code", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(oldPlain, KeyPrefix) || len(oldPlain) != 46 || old.Prefix != oldPlain[:8] {
		t.Fatalf("%q %+v", oldPlain, old)
	}
	other, _, _ := a.Keys.Issue("ah_two", "claude-code", nil) // 另一台设备的同名 key
	fresh, freshPlain, _ := a.Keys.Issue("ah_one", "claude-code", []string{"deepseek/v4", "deepseek/v4"})
	if len(fresh.Models) != 1 || !fresh.Allows("deepseek/v4") || fresh.Allows("openai/gpt") || !old.Allows("anything") {
		t.Fatalf("models %v", fresh.Models)
	}
	// 只签发不吊销：旧 key 还能用
	if _, ok := a.Keys.Verify(oldPlain); !ok {
		t.Fatal("issuing revoked the old key")
	}
	revoked, err := a.Keys.RevokeByName("ah_one", "claude-code", fresh.ID)
	if err != nil || len(revoked) != 1 || revoked[0].ID != old.ID {
		t.Fatalf("revoked %+v, %v", revoked, err)
	}
	if _, ok := a.Keys.Verify(oldPlain); ok {
		t.Fatal("old key still verifies")
	}
	if _, ok := a.Keys.Get(other.ID); !ok {
		t.Fatal("another device's key was revoked")
	}
	if k, ok := a.Keys.Verify(freshPlain); !ok || k.ID != fresh.ID {
		t.Fatal("new key doesn't verify")
	}
	if again, err := a.Keys.RevokeByName("ah_one", "claude-code", fresh.ID); err != nil || len(again) != 0 {
		t.Fatalf("not idempotent: %+v %v", again, err)
	}
	// 重新加载
	a = load(t, dir, nil)
	if _, ok := a.Keys.Verify(oldPlain); ok {
		t.Fatal("revoked key back after reload")
	}
	if _, ok := a.Keys.Verify(freshPlain); !ok {
		t.Fatal("key lost after reload")
	}
	b, _ := os.ReadFile(filepath.Join(dir, KeysFile))
	if strings.Contains(string(b), freshPlain) {
		t.Fatal("keys.json holds the plaintext")
	}
}

// 删除管理 header 并连带吊销：这一组签发的 key 失效，其他组的不受影响；
// 之后用同名重新 add，新组 id 不同，不接管旧组的 key。
func TestRemoveHeaderRevokesKeys(t *testing.T) {
	a := load(t, t.TempDir(), nil)
	lost, _, _ := a.Headers.Add("lost-laptop", "")
	desk, _, _ := a.Headers.Add("desktop", "")
	_, lostPlain, _ := a.Keys.Issue(lost.ID, "codex", nil)
	_, deskPlain, _ := a.Keys.Issue(desk.ID, "codex", nil)
	kept, keptPlain, _ := a.Keys.Issue(lost.ID, "kept", nil)

	// 不带 revokeKeys：key 保留
	_, revoked, err := a.RemoveHeader("lost-laptop", false, "")
	if err != nil || len(revoked) != 0 {
		t.Fatalf("%+v %v", revoked, err)
	}
	if _, ok := a.Keys.Verify(lostPlain); !ok {
		t.Fatal("key revoked without revokeKeys")
	}
	if _, ok := a.OwnerName(kept.Owner); ok {
		t.Fatal("owner of a removed group still has a name")
	}
	// 同名重建：新的组 id
	again, _, _ := a.Headers.Add("lost-laptop", "")
	if again.ID == lost.ID {
		t.Fatal("re-added group got the old id")
	}
	if r, _ := a.Keys.RevokeByName(again.ID, "codex", ""); len(r) != 0 {
		t.Fatal("new group could clean up the old group's keys")
	}

	// 带 revokeKeys
	_, revoked, err = a.RemoveHeader("desktop", true, "")
	if err != nil || len(revoked) != 1 {
		t.Fatalf("%+v %v", revoked, err)
	}
	if _, ok := a.Keys.Verify(deskPlain); ok {
		t.Fatal("key survived revokeKeys")
	}
	if _, ok := a.Keys.Verify(keptPlain); !ok {
		t.Fatal("another group's key was revoked")
	}
}

// 文件读不出、也没有可用的 .bak 时加载失败（Daemon 拒绝启动），不当作“没有凭证”。
func TestUnreadableFilesFailClosed(t *testing.T) {
	for _, name := range []string{AdminHeadersFile, KeysFile} {
		t.Run(name, func(t *testing.T) {
			lastgood.Reset()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), make([]byte, 100), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir, nil); !errors.Is(err, atomicfile.ErrUnreadable) {
				t.Fatalf("err = %v, want ErrUnreadable", err)
			}
		})
	}
}

// 回退只到 Mirror 的 .bak（刚写入的那一代），吊销不会因为文件损坏而失效。
func TestCorruptKeysFallBackWithoutResurrecting(t *testing.T) {
	lastgood.Reset()
	dir := t.TempDir()
	a := load(t, dir, nil)
	k, plain, _ := a.Keys.Issue("ah_x", "codex", nil)
	if _, err := a.Keys.Revoke(k.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, KeysFile), make([]byte, 50), 0o600); err != nil {
		t.Fatal(err)
	}
	a = load(t, dir, nil)
	if _, ok := a.Keys.Verify(plain); ok {
		t.Fatal("a revoked key came back from the backup")
	}
}

func TestKeyFromRequest(t *testing.T) {
	cases := map[string]func(*http.Request){
		"bearer":   func(r *http.Request) { r.Header.Set("Authorization", "Bearer bk-a") },
		"x-api":    func(r *http.Request) { r.Header.Set("x-api-key", "bk-a") },
		"x-goog":   func(r *http.Request) { r.Header.Set("x-goog-api-key", "bk-a") },
		"query":    func(r *http.Request) { r.URL.RawQuery = "key=bk-a" },
		"lowerbea": func(r *http.Request) { r.Header.Set("Authorization", "bearer bk-a") },
	}
	for name, set := range cases {
		r := httptest.NewRequest("POST", "/v1/messages", nil)
		set(r)
		if got := KeyFromRequest(r); got != "bk-a" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := KeyFromRequest(httptest.NewRequest("GET", "/", nil)); got != "" {
		t.Errorf("none: %q", got)
	}
}
