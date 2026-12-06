package config

import (
	"flag"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// shortDir 是一个路径短的临时目录：macOS 的 t.TempDir() 带上测试名后很长，
// 拼上 .config/birdie/birdied.sock 会超过 Unix socket 的路径上限。
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "bd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func env(m map[string]string) Getenv { return func(k string) string { return m[k] } }

func parse(t *testing.T, e map[string]string, args ...string) (Config, error) {
	t.Helper()
	var c Config
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	c.BindServe(fs, env(e))
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	return c, c.FinishServe()
}

func TestDefaults(t *testing.T) {
	home := shortDir(t)
	c, err := parse(t, map[string]string{"HOME": home, "APPDATA": filepath.Join(home, "AppData")})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".config", "birdie")
	if runtime.GOOS == "windows" {
		want = filepath.Join(home, "AppData", "birdie")
	}
	if c.DataDir != want {
		t.Errorf("DataDir = %s, want %s", c.DataDir, want)
	}
	if c.Listen != DefaultListen || c.AdminListen != DefaultAdminListen {
		t.Errorf("listen %s / %s", c.Listen, c.AdminListen)
	}
	if c.CacheDir != filepath.Join(want, "cache") || c.ControlSocket != filepath.Join(want, "birdied.sock") {
		t.Errorf("cache %s socket %s", c.CacheDir, c.ControlSocket)
	}
	if c.LogLevel != slog.LevelInfo || c.ShutdownTimeout != 30*time.Second || c.AdminHeader != nil {
		t.Errorf("%+v", c)
	}
}

func TestXDGConfigHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 用 APPDATA")
	}
	x := shortDir(t)
	c, err := parse(t, map[string]string{"HOME": shortDir(t), "XDG_CONFIG_HOME": x})
	if err != nil || c.DataDir != filepath.Join(x, "birdie") {
		t.Fatalf("%s, %v", c.DataDir, err)
	}
}

func TestPrecedence(t *testing.T) {
	e := map[string]string{"HOME": shortDir(t), "BIRDIE_LISTEN": "127.0.0.1:4000", "BIRDIE_LOG_LEVEL": "debug"}
	c, err := parse(t, e)
	if err != nil || c.Listen != "127.0.0.1:4000" || c.LogLevel != slog.LevelDebug {
		t.Fatalf("env: %s %v, %v", c.Listen, c.LogLevel, err)
	}
	c, err = parse(t, e, "--listen", "127.0.0.1:5000")
	if err != nil || c.Listen != "127.0.0.1:5000" {
		t.Fatalf("flag over env: %s, %v", c.Listen, err)
	}
}

func TestAdminHeader(t *testing.T) {
	c, err := parse(t, map[string]string{"HOME": shortDir(t), "BIRDIE_ADMIN_HEADER": "X-Ops-Key: 0123456789abcdefXYZ"})
	if err != nil || c.AdminHeader == nil || c.AdminHeader.Name != "X-Ops-Key" || c.AdminHeader.Value != "0123456789abcdefXYZ" {
		t.Fatalf("%+v, %v", c.AdminHeader, err)
	}
	for _, bad := range []string{"novalue", "X-Key: short", "Bad Name: 0123456789abcdefXYZ", "X-Key: 0123456789 abcdefXYZ"} {
		if _, err := ParseHeader(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTrustedPlugins(t *testing.T) {
	c, err := parse(t, map[string]string{"HOME": shortDir(t), "BIRDIE_TRUSTED_PLUGINS": "example.com/a@v0.1.0 example.com/b@*"})
	if err != nil || len(c.TrustedPlugins) != 2 || c.TrustedPlugins[1] != (TrustedPlugin{"example.com/b", "*"}) {
		t.Fatalf("%+v, %v", c.TrustedPlugins, err)
	}
	if _, err := parse(t, map[string]string{"HOME": shortDir(t), "BIRDIE_TRUSTED_PLUGINS": "example.com/a"}); err == nil {
		t.Fatal("module without version accepted")
	}
}

func TestInvalid(t *testing.T) {
	home := map[string]string{"HOME": shortDir(t)}
	for _, args := range [][]string{
		{"--listen", "nope"},
		{"--listen", "127.0.0.1:1", "--admin-listen", "127.0.0.1:1"},
		{"--public-url", "ftp://x"},
		{"--log-level", "loud"},
	} {
		if _, err := parse(t, home, args...); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	if _, err := parse(t, home, "--listen", "127.0.0.1:0", "--admin-listen", "127.0.0.1:0"); err != nil {
		t.Errorf("two :0 listeners rejected (each gets its own port): %v", err)
	}
	if _, err := parse(t, map[string]string{"HOME": shortDir(t), "BIRDIE_SHUTDOWN_TIMEOUT": "soon"}); err == nil {
		t.Error("bad BIRDIE_SHUTDOWN_TIMEOUT accepted")
	}
}

func TestSocketPathTooLong(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 120))
	_, err := parse(t, map[string]string{"HOME": shortDir(t)}, "--data-dir", long)
	if err == nil || !strings.Contains(err.Error(), "--control-socket") {
		t.Fatalf("err = %v", err)
	}
	if _, err := parse(t, map[string]string{"HOME": shortDir(t)}, "--data-dir", long, "--control-socket", filepath.Join(shortDir(t), "s.sock")); err != nil {
		t.Fatalf("short socket path still rejected: %v", err)
	}
}
