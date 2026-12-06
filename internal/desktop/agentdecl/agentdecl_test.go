package agentdecl

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/agentdecl"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// testEnv 是一个临时的主目录；环境变量从 vars 里取。
func testEnv(t *testing.T, vars map[string]string) Env {
	t.Helper()
	home := t.TempDir()
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	return Env{Home: home, GOOS: runtime.GOOS, Getenv: func(k string) string { return vars[k] }}
}

const exampleDecl = `{
  "schema": "birdie.agent/v0", "id": "example-cli", "name": "Example CLI", "protocol": "chat",
  "detect": {"bin": ["example"]}, "connect": "config",
  "files": [{"path": "~/.example/config.json", "format": "json", "dirEnv": ["EXAMPLE_HOME"],
    "fields": [
      {"key": "api.baseUrl", "kind": "endpoint", "value": "{{endpoint}}"},
      {"key": "api.key", "kind": "secret", "value": "{{apiKey}}"},
      {"key": "api.model", "kind": "model", "value": "birdie/{{model}}"},
      {"key": "api.small", "kind": "model", "value": "birdie/{{model}}", "follows": "api.model"},
      {"key": "api.models", "kind": "modelList", "shape": "map", "each": {"name": "{{model.name}}", "limit": {"context": "{{model.context}}"}, "efforts": "{{model.efforts}}"}},
      {"key": "hooks.after", "kind": "fixed", "value": "echo hi & <done>"}
    ]}]
}`

func mustParse(t *testing.T, src string) *agentdecl.Decl {
	t.Helper()
	d, err := agentdecl.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func fileDecl(path string) string {
	return strings.Replace(exampleDecl, "~/.example/config.json", path, 1)
}

// 路径：必须被拒绝的每种一个用例（§9 的 agentdecl 一行）。
func TestResolveRejects(t *testing.T) {
	env := testEnv(t, map[string]string{"EXAMPLE_HOME": "/etc", "XDG_CONFIG_HOME": ""})
	outside := t.TempDir() // 不在 env.Home 下
	cases := map[string]string{
		"contains ..":              "~/../etc/passwd",
		"absolute":                 "/etc/example.json",
		"unknown variable":         "${HOME}/x.json",
		"ssh":                      "~/.ssh/config",
		"shell start-up file":      "~/.zshrc",
		"launch agents":            "~/Library/LaunchAgents/x.plist",
		"systemd units":            "~/.config/systemd/user/x.service",
		"birdie's own data folder": "~/.config/birdie/providers.json",
	}
	env.Forbidden = []string{filepath.Join(env.Home, ".config", "birdie")}
	for name, p := range cases {
		a := &Agent{Decl: mustParse(t, fileDecl(p))}
		a.Decl.Files[0].DirEnv = nil
		if _, err := a.Files(env); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("%s (%s): %v", name, p, err)
		}
	}
	// 环境变量把目录指到主目录外：非内置的拒绝，内置的允许（CLAUDE_CONFIG_DIR 的合法用法）
	env2 := testEnv(t, map[string]string{"EXAMPLE_HOME": outside})
	a := &Agent{Decl: mustParse(t, exampleDecl)}
	if _, err := a.Files(env2); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("dirEnv outside home, not built in: %v", err)
	}
	a.Builtin = true
	if files, err := a.Files(env2); err != nil || files[0] != filepath.Join(outside, "config.json") {
		t.Errorf("dirEnv outside home, built in: %v %v", files, err)
	}
	// 内置的也不能进禁区
	env3 := testEnv(t, nil)
	env3.Getenv = func(k string) string {
		if k == "EXAMPLE_HOME" {
			return filepath.Join(env3.Home, ".ssh")
		}
		return ""
	}
	if _, err := a.Files(env3); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("built in, dirEnv into ~/.ssh: %v", err)
	}
}

// 符号链接逃出主目录：加载时就拒绝；加载之后才把目录换成指向外面的链接，写入前的检查也拒绝。
func TestSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	env := testEnv(t, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(env.Home, ".example")); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Decl: mustParse(t, exampleDecl)}
	if _, err := a.Files(env); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("link out of home at load: %v", err)
	}
	os.Remove(filepath.Join(env.Home, ".example"))
	os.MkdirAll(filepath.Join(env.Home, ".example"), 0o755)
	if _, err := a.Files(env); err != nil {
		t.Fatalf("a plain folder: %v", err)
	}
	// 换成链接：写入前重新解析时拒绝
	os.RemoveAll(filepath.Join(env.Home, ".example"))
	os.Symlink(outside, filepath.Join(env.Home, ".example"))
	if _, err := Plan(env, a, Vars{Origin: "http://127.0.0.1:3525", APIKey: "bk-x", Model: "m"}); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("link swapped in before writing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "config.json")); err == nil {
		t.Fatal("wrote outside home")
	}
}

func TestRenderAndDryRun(t *testing.T) {
	env := testEnv(t, nil)
	a := &Agent{Decl: mustParse(t, exampleDecl)}
	cfg := filepath.Join(env.Home, ".example", "config.json")
	os.MkdirAll(filepath.Dir(cfg), 0o755)
	os.WriteFile(cfg, []byte("{\n  // mine\n  \"api\": {\"key\": \"sk-mine-123456789\", \"model\": \"gpt-x\"},\n  \"theme\": \"dark\",\n}\n"), 0o644)
	v := Vars{Origin: "http://127.0.0.1:3525/", APIKey: "bk-abcdefghijklmnop", Model: "deepseek/v4",
		Models: []Model{{ID: "deepseek/v4", Name: "DeepSeek V4", Context: 128000, Efforts: []string{"low", "high"}}, {ID: "group/x"}}}
	changes, err := DryRun(env, a, v)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Change{}
	for _, c := range changes {
		got[c.Key] = c
	}
	if c := got["api.baseUrl"]; c.After != "http://127.0.0.1:3525/v1" || !c.Absent {
		t.Errorf("endpoint: %+v", c)
	}
	if c := got["api.key"]; c.After != "••••mnop" || c.Before != "••••6789" || strings.Contains(FormatDiff(changes), "abcdefgh") {
		t.Errorf("secret not masked: %+v", c)
	}
	if c := got["hooks.after"]; c.After != "echo hi & <done>" {
		t.Errorf("fixed values are shown as they are: %+v", c)
	}
	if c := got["api.model"]; c.After != "birdie/deepseek/v4" || c.Before != "gpt-x" {
		t.Errorf("model: %+v", c)
	}
	// 试写差异和实际写入一致
	plan, err := Plan(env, a, v)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range plan {
		if err := Write(w.Path, w.Format, w.Owned, w.KVs()); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range changes {
		raw, ok, err := Read(cfg, "json", c.Key)
		if err != nil || !ok {
			t.Fatalf("%s: %v", c.Key, err)
		}
		shown := display(raw)
		if c.Kind == "secret" {
			shown = Mask(shown)
		}
		if c.Kind != "modelList" && shown != c.After {
			t.Errorf("%s: dry run said %q, wrote %q", c.Key, c.After, shown)
		}
	}
	b, _ := os.ReadFile(cfg)
	for _, want := range []string{"// mine", `"theme": "dark"`, `"context": 128000`, `"efforts": [`, `"group/x"`, `"name": "group/x"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %s:\n%s", want, b)
		}
	}
	if m, ok, _ := Primary(env, a); !ok || m != "deepseek/v4" {
		t.Errorf("primary: %q %v", m, ok)
	}
}

// 四种格式的读写往返；删除；坏文件读出 ErrUnreadable，写入时原样不动。
func TestFormats(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		format, name, before string
		key                  string
	}{
		{"json", "a.json", "{\n\t\"keep\": 1\n}\n", "x.y"},
		{"toml", "a.toml", "# mine\nkeep = 1\n\n[other]\nk = \"v\"\n", "model_providers.birdie.base_url"},
		{"toml", "b.toml", "keep = 1\n", "model"},
		{"yaml", "a.yaml", "# mine\nkeep: 1\n", "x.y"},
		{"env", "a.env", "# mine\nKEEP=1\n", "BIRDIE_URL"},
	}
	for _, c := range cases {
		p := filepath.Join(dir, c.name)
		os.WriteFile(p, []byte(c.before), 0o644)
		if _, ok, err := Read(p, c.format, c.key); ok || err != nil {
			t.Fatalf("%s: before: %v %v", c.name, ok, err)
		}
		prune, err := MissingAncestor(p, c.format, c.key)
		if err != nil {
			t.Fatal(err)
		}
		val := json.RawMessage(`"http://127.0.0.1:3525/v1"`)
		if err := Write(p, c.format, false, []KV{{Key: c.key, Value: val}}); err != nil {
			t.Fatalf("%s: write: %v", c.name, err)
		}
		got, ok, err := Read(p, c.format, c.key)
		if err != nil || !ok || Canonical(got) != Canonical(val) {
			t.Fatalf("%s: read back %s %v %v", c.name, got, ok, err)
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(c.before, "mine") && !strings.Contains(string(b), "mine") {
			t.Errorf("%s: comment lost:\n%s", c.name, b)
		}
		if err := Write(p, c.format, false, []KV{{Key: c.key, Prune: prune}}); err != nil {
			t.Fatalf("%s: delete: %v", c.name, err)
		}
		if b, _ := os.ReadFile(p); string(b) != c.before {
			t.Errorf("%s: set then delete is not byte for byte:\n%q\nwant\n%q", c.name, b, c.before)
		}
	}
	// 用户在 birdie 新建的上级里另加了键：只删 birdie 的，上级保留
	pj := filepath.Join(dir, "p.json")
	os.WriteFile(pj, []byte("{}\n"), 0o644)
	anc, _ := MissingAncestor(pj, "json", "env.A")
	if anc != "env" {
		t.Fatalf("missing ancestor %q", anc)
	}
	Write(pj, "json", false, []KV{{Key: "env.A", Value: json.RawMessage(`"1"`)}})
	Write(pj, "json", false, []KV{{Key: "env.U", Value: json.RawMessage(`"mine"`)}})
	if err := Write(pj, "json", false, []KV{{Key: "env.A", Prune: anc}}); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := Read(pj, "json", "env"); !ok || Canonical(v) != `{"U":"mine"}` {
		t.Fatalf("user's key in a folder birdie made: %s %v", v, ok)
	}
	// TOML 的非字符串值：数字、数组、内联表
	p := filepath.Join(dir, "v.toml")
	if err := Write(p, "toml", false, []KV{{Key: "n", Value: json.RawMessage(`5`)}, {Key: "t.arr", Value: json.RawMessage(`["a","b\"c"]`)}, {Key: "t.obj", Value: json.RawMessage(`{"x":true,"y":1.5}`)}}); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"n": `5`, "t.arr": `["a","b\"c"]`, "t.obj": `{"x":true,"y":1.5}`} {
		if got, ok, err := Read(p, "toml", k); err != nil || !ok || Canonical(got) != Canonical(json.RawMessage(want)) {
			t.Errorf("toml %s: %s %v %v", k, got, ok, err)
		}
	}
	// 坏文件：读是 ErrUnreadable，写拒绝，文件原样
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("{\"a\": "), 0o644)
	var ue *ErrUnreadable
	if _, _, err := Read(bad, "json", "a"); !errors.As(err, &ue) {
		t.Errorf("bad json read: %v", err)
	}
	if err := Write(bad, "json", false, []KV{{Key: "a", Value: json.RawMessage(`1`)}}); err == nil {
		t.Error("wrote into a broken file")
	}
	if b, _ := os.ReadFile(bad); string(b) != "{\"a\": " {
		t.Errorf("broken file changed: %q", b)
	}
	// owned 文件是 0600
	own := filepath.Join(dir, "own", "birdie.env")
	if err := Write(own, "env", true, []KV{{Key: "K", Value: json.RawMessage(`"v"`)}}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(own); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("owned file mode %v", fi.Mode())
	}
}

func TestLoad(t *testing.T) {
	env := testEnv(t, nil)
	dir := filepath.Join(env.Home, "agents")
	os.MkdirAll(dir, 0o700)
	builtin := [][]byte{[]byte(exampleDecl)}
	write := func(name, src string) { os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600) }
	other := strings.NewReplacer(`"id": "example-cli"`, `"id": "other"`, "~/.example/config.json", "~/.other/config.json").Replace(exampleDecl)
	write("a-other.agent.json", other)
	write("b-same-id.agent.json", strings.Replace(exampleDecl, "~/.example/config.json", "~/.x/c.json", 1))
	write("c-same-key.agent.json", strings.NewReplacer(`"id": "example-cli"`, `"id": "thief"`).Replace(exampleDecl))
	write("d-newer.agent.json", strings.Replace(other, "birdie.agent/v0", "birdie.agent/v9", 1))
	write("e-escape.agent.json", strings.NewReplacer(`"id": "other"`, `"id": "escape"`, "~/.other/config.json", "~/.ssh/config.json").Replace(other))
	write("ignored.json", "not a declaration")
	conf, err := OpenConfirmations(filepath.Join(dir, "confirmed.json"))
	if err != nil {
		t.Fatal(err)
	}
	agents, problems, err := Load(env, builtin, dir, conf)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 2 || agents[0].ID() != "example-cli" || !agents[0].Confirmed || agents[1].ID() != "other" || agents[1].Confirmed {
		t.Fatalf("agents: %+v", agents)
	}
	if agents[1].KeyName("-dev") != "ext-other-dev" || agents[0].KeyName("") != "example-cli" {
		t.Fatalf("key names")
	}
	want := map[string]string{"b-same-id": "taken", "c-same-key": "written by example-cli", "d-newer": "newer birdie", "e-escape": "may not touch"}
	if len(problems) != len(want) {
		t.Fatalf("problems: %v", problems)
	}
	for _, p := range problems {
		name := strings.TrimSuffix(filepath.Base(p.Source), ".agent.json")
		if !strings.Contains(p.Error(), want[name]) {
			t.Errorf("%s: %v", name, p)
		}
	}
	// 确认后生效；内容一变就要重新确认
	if err := conf.Confirm("other", agents[1].Hash); err != nil {
		t.Fatal(err)
	}
	conf2, _ := OpenConfirmations(filepath.Join(dir, "confirmed.json"))
	agents, _, _ = Load(env, builtin, dir, conf2)
	if !agents[1].Confirmed {
		t.Fatal("not confirmed after Confirm")
	}
	write("a-other.agent.json", strings.Replace(other, "Example CLI", "Example CLI 2", 1))
	agents, _, _ = Load(env, builtin, dir, conf2)
	if agents[1].Confirmed {
		t.Fatal("a changed declaration kept its confirmation")
	}
}

func TestLaunchRender(t *testing.T) {
	d := mustParse(t, `{"schema": "birdie.agent/v0", "id": "agy", "name": "agy", "protocol": "gemini",
	  "detect": {"bin": ["agy"]}, "connect": "launch",
	  "files": [
	    {"path": "~/.gemini/birdie.env", "format": "env", "owned": true, "fields": [
	      {"key": "GOOGLE_GEMINI_BASE_URL", "kind": "endpoint", "value": "{{endpoint}}"},
	      {"key": "GEMINI_API_KEY", "kind": "secret", "value": "{{apiKey}}"}]},
	    {"path": "~/.gemini/birdie-settings.json", "format": "json", "owned": true, "fields": [
	      {"key": "model", "kind": "model", "value": "{{model}}"}]}],
	  "launch": ["agy", "--settings", "{{file:1}}", "--model", "{{model}}"]}`)
	got, err := RenderLaunch(d, Vars{Origin: "http://127.0.0.1:3525", Model: "m"}, []string{"/h/.gemini/birdie.env", "/h/.gemini/birdie-settings.json"})
	if err != nil || strings.Join(got, " ") != "agy --settings /h/.gemini/birdie-settings.json --model m" {
		t.Fatalf("%q %v", got, err)
	}
}

// --check-agent：打印路径和试写差异，不改任何文件；和内置声明冲突时报错。
func TestCheckFile(t *testing.T) {
	env := testEnv(t, nil)
	p := filepath.Join(t.TempDir(), "x.agent.json")
	os.WriteFile(p, []byte(exampleDecl), 0o600)
	var out strings.Builder
	if err := CheckFile(env, p, nil, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"example-cli", "ext-example-cli", filepath.Join(env.Home, ".example", "config.json"), "••••0000", "echo hi & <done>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	if _, err := os.Stat(filepath.Join(env.Home, ".example")); err == nil {
		t.Error("--check-agent wrote files")
	}
	if err := CheckFile(env, p, [][]byte{[]byte(exampleDecl)}, &out); err == nil || !strings.Contains(err.Error(), "taken") {
		t.Errorf("conflict with a built-in: %v", err)
	}
}
