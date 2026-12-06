package birdied

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func runCmd(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestVersionClientOnly(t *testing.T) {
	code, out, errOut := runCmd("version", "--client")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{"Client:", "API version: " + api.Version, "Build:       official"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Server:") {
		t.Error("--client printed the server part")
	}
}

// 没有 Daemon 时：Client 部分照常输出，Server 部分说明原因，退出码 2。
func TestVersionWithoutDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "bd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	code, out, _ := runCmd("version", "--data-dir", dir)
	if code != 2 || !strings.Contains(out, "Client:") || !strings.Contains(out, "not running") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}

func TestAdminHeaderWithoutDaemon(t *testing.T) {
	dir, err := os.MkdirTemp("", "bd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	code, _, errOut := runCmd("admin-header", "list", "--data-dir", dir)
	if code != 2 || !strings.Contains(errOut, filepath.Join(dir, "birdied.sock")) {
		t.Fatalf("exit %d: %s", code, errOut)
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"nope"},
		{"admin-header"},
		{"admin-header", "add"},
		{"admin-header", "list", "extra"},
		{"admin-header", "rotate", "x", "--revoke-keys"},
		{"serve", "--log-level", "loud"},
		{"serve", "--bogus"},
	} {
		if code, _, _ := runCmd(args...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, exitUsage)
		}
	}
}

func TestHelp(t *testing.T) {
	code, out, _ := runCmd("help")
	if code != 0 || !strings.Contains(out, "Usage") {
		t.Fatalf("exit %d: %q", code, out)
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	j := fs.Bool("json", false, "")
	h := fs.String("header", "", "")
	pos, err := parseInterspersed(fs, []string{"add", "laptop", "--json", "--header", "X-K", "--", "--literal"})
	if err != nil || !*j || *h != "X-K" || !reflect.DeepEqual(pos, []string{"add", "laptop", "--literal"}) {
		t.Fatalf("pos %q json %v header %q err %v", pos, *j, *h, err)
	}
}

// --env-file 只设代理变量，别的拒绝；BOM、注释、空行都认。
func TestApplyEnvFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.env")
	os.WriteFile(good, []byte("\xef\xbb\xbf# proxy\n\nHTTPS_PROXY = http://user:pw@proxy:8080\nNO_PROXY=localhost\n"), 0o600)
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("NO_PROXY", "")
	if err := applyEnvFile([]string{"--data-dir", "x", "--env-file", good}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("HTTPS_PROXY") != "http://user:pw@proxy:8080" || os.Getenv("NO_PROXY") != "localhost" {
		t.Fatalf("env: %q %q", os.Getenv("HTTPS_PROXY"), os.Getenv("NO_PROXY"))
	}
	bad := filepath.Join(dir, "bad.env")
	os.WriteFile(bad, []byte("PATH=/tmp\n"), 0o600)
	if err := applyEnvFile([]string{"--env-file=" + bad}); err == nil || !strings.Contains(err.Error(), "only") {
		t.Fatalf("PATH accepted: %v", err)
	}
	if err := applyEnvFile([]string{"--env-file", filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("missing file accepted")
	}
	if err := applyEnvFile([]string{"--listen", "x"}); err != nil {
		t.Fatal(err)
	}
}
