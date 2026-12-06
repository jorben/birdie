package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestParseWith(t *testing.T) {
	good := map[string]pluginSpec{
		"github.com/a/p":            {Module: "github.com/a/p"},
		"github.com/a/p@v0.3.1":     {Module: "github.com/a/p", Version: "v0.3.1"},
		"github.com/a/p=../p":       {Module: "github.com/a/p", Path: "../p"},
		" example.com/x/y@master ":  {Module: "example.com/x/y", Version: "master"},
		"github.com/jorben/birdie2": {Module: "github.com/jorben/birdie2"},
	}
	for in, want := range good {
		if got, err := parseWith(in); err != nil || got != want {
			t.Errorf("%q: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "nodot", "github.com/a/p@", "github.com/a/p=", "github.com/jorben/birdie", "github.com/jorben/birdie/pkg/plugin", "github.com/jorben/birdie/internal/x"} {
		if _, err := parseWith(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestMajorMinor(t *testing.T) {
	for in, want := range map[string]string{"v0.1.0": "v0.1", "v0.1.7": "v0.1", "v1.2.3-pre": "v1.2", "v0.0.0-20260101000000-abcdef": "v0.0"} {
		if got := majorMinor(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// exe 是 Windows 上可执行文件的扩展名：CreateProcess 给没有扩展名的文件名补 .exe。
var exe = map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

// repo 是主仓库的根目录。
func repo(t *testing.T) string {
	t.Helper()
	r, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func runBuild(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(args, strings.NewReader(""), &out, &errb)
	return code, out.String() + errb.String()
}

func goVersionM(t *testing.T, bin string) string {
	t.Helper()
	b, err := exec.Command("go", "version", "-m", bin).CombinedOutput()
	if err != nil {
		t.Fatalf("go version -m: %v\n%s", err, b)
	}
	return string(b)
}

// W11 的验收：用 birdie-build 编进测试插件，go version -m 里能看到它，纯净版里没有；本地联调模式
// 同时替换主 module 和 pkg/plugin；非交互时没有 --accept-community-plugins=yes 就不构建。
// 全部是本地模块，GOPROXY=off 证明不需要联网。
func TestBuildLocal(t *testing.T) {
	if testing.Short() {
		t.Skip("builds birdied")
	}
	t.Setenv("GOPROXY", "off")
	root := repo(t)
	out := t.TempDir()
	plugin := "github.com/jorben/birdie/test/fakeplugin=" + filepath.Join(root, "test", "fakeplugin")

	bin := filepath.Join(out, "custom"+exe)
	code, log := runBuild(t, "--birdie", root, "--with", plugin, "--out", bin)
	if code != 1 || !strings.Contains(log, "--accept-community-plugins=yes") || !strings.Contains(log, "community plugin") {
		t.Fatalf("without consent: %d\n%s", code, log)
	}
	if _, err := os.Stat(bin); err == nil {
		t.Fatal("built without consent")
	}
	code, log = runBuild(t, "--birdie", root, "--with", plugin, "--out", bin, "--accept-community-plugins=yes")
	if code != 0 {
		t.Fatalf("%d\n%s", code, log)
	}
	m := goVersionM(t, bin)
	for _, want := range []string{
		"github.com/jorben/birdie/test/fakeplugin",
		"=>\t" + root + "\t",
		"=>\t" + filepath.Join(root, "pkg", "plugin") + "\t",
		"CGO_ENABLED=0",
		"path\tbirdie.build/birdied",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("go version -m lacks %q:\n%s", want, m)
		}
	}
	if b, err := exec.Command(bin, "version").CombinedOutput(); !strings.Contains(string(b), "Build:       custom") {
		t.Errorf("version: %v\n%s", err, b)
	}
	for _, name := range []string{"go.mod", "main.go"} {
		if _, err := os.Stat(filepath.Join(bin+".build", name)); err != nil {
			t.Errorf("%s not kept: %v", name, err)
		}
	}
	if src, _ := os.ReadFile(filepath.Join(bin+".build", "main.go")); !strings.Contains(string(src), `_ "github.com/jorben/birdie/test/fakeplugin"`) {
		t.Errorf("main.go:\n%s", src)
	}

	// 纯净版：没有 --with 时不用确认，二进制里没有插件，报告 official
	pure := filepath.Join(out, "pure"+exe)
	if code, log := runBuild(t, "--birdie", root, "--out", pure); code != 0 {
		t.Fatalf("pure: %d\n%s", code, log)
	}
	if m := goVersionM(t, pure); strings.Contains(m, "fakeplugin") || !strings.Contains(m, "path\tgithub.com/jorben/birdie/cmd/birdied") {
		t.Errorf("pure build:\n%s", m)
	}
	if b, _ := exec.Command(pure, "version").CombinedOutput(); !strings.Contains(string(b), "Build:       official") || !strings.Contains(string(b), "Version:     dev") {
		t.Errorf("pure version:\n%s", b)
	}
}

// writeModule 在临时目录里写一个插件 module。
func writeModule(t *testing.T, mod, gomodRequire, src string) string {
	t.Helper()
	dir := t.TempDir()
	gomod := "module " + mod + "\n\ngo 1.25\n\nrequire (\n" + gomodRequire + ")\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// 构建前检查：插件 import 了主 module 的包、插件要的 pkg/plugin 次版本不同，都不构建。
func TestRejectsBadPlugins(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go mod tidy")
	}
	t.Setenv("GOPROXY", "off")
	root := repo(t)
	importsAPI := writeModule(t, "example.com/importsapi",
		"\tgithub.com/jorben/birdie v0.0.0\n\tgithub.com/jorben/birdie/pkg/plugin v0.1.0\n",
		"package importsapi\n\nimport (\n\t_ \"github.com/jorben/birdie/pkg/api\"\n\t_ \"github.com/jorben/birdie/pkg/plugin\"\n)\n")
	code, log := runBuild(t, "--birdie", root, "--with", "example.com/importsapi="+importsAPI, "--out", filepath.Join(t.TempDir(), "x"), "--accept-community-plugins=yes")
	if code != 1 || !strings.Contains(log, "example.com/importsapi imports github.com/jorben/birdie/pkg/api") {
		t.Fatalf("imports birdie: %d\n%s", code, log)
	}

	newer := writeModule(t, "example.com/newer",
		"\tgithub.com/jorben/birdie/pkg/plugin v0.2.0\n",
		"package newer\n\nimport _ \"github.com/jorben/birdie/pkg/plugin\"\n")
	code, log = runBuild(t, "--birdie", root, "--with", "example.com/newer="+newer, "--out", filepath.Join(t.TempDir(), "x"), "--accept-community-plugins=yes")
	if code != 1 || !strings.Contains(log, "example.com/newer is written for github.com/jorben/birdie/pkg/plugin@v0.2.0") {
		t.Fatalf("plugin interface mismatch: %d\n%s", code, log)
	}

	if code, log := runBuild(t, "--birdie", t.TempDir()+string(os.PathSeparator), "--out", "x"); code != exitUsage {
		t.Fatalf("not a checkout: %d\n%s", code, log)
	}
	if code, _ := runBuild(t, "--accept-community-plugins=maybe", "--birdie", root); code != exitUsage {
		t.Fatal("bad --accept-community-plugins accepted")
	}
}
