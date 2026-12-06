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
