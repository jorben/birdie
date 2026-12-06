package agents

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/localhost"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
	"github.com/jorben/birdie/pkg/edit"
	"github.com/tidwall/jsonc"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// 内置声明都能加载（看不懂的、冲突的会让桌面端起不来），首批 4 个都在，而且都完全由声明表达（§1.1 第 6 条）。
func TestBuiltinLoad(t *testing.T) {
	env := agentdecl.Env{Home: t.TempDir(), GOOS: runtime.GOOS, Getenv: func(string) string { return "" }}
	agents, problems, err := agentdecl.Load(env, Builtin(), "", nil)
	if err != nil || len(problems) > 0 {
		t.Fatal(err, problems)
	}
	var ids []string
	for _, a := range agents {
		ids = append(ids, a.ID())
		if !a.Builtin || !a.Confirmed {
			t.Errorf("%s: not built in / confirmed", a.ID())
		}
	}
	if strings.Join(ids, ",") != "agy,claude-code,codex,opencode" {
		t.Fatalf("built-in agents: %v", ids)
	}
}

// world 是一个真实的 birdied（带一个假厂商）加一个临时的主目录，四个 Agent 共用。
type world struct {
	t      *testing.T
	d      *testdaemon.Daemon
	cl     *client.Client
	env    agentdecl.Env
	vars   map[string]string
	agents map[string]*agentdecl.Agent
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, vars: map[string]string{}}
	w.d = testdaemon.Start(t, testdaemon.ShortDir(t))
	h, v := w.d.AdminHeader(t, "laptop")
	w.cl = client.New(w.d.AdminURL(), h, v)
	up := testdaemon.Upstream(t, "fast", "slow")
	if _, err := w.cl.CreateProvider(context.Background(), api.ProviderSpec{ID: "up", Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-up-zxcvbnmasd"}}}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	w.env = agentdecl.Env{Home: home, GOOS: runtime.GOOS, Getenv: func(k string) string { return w.vars[k] }}
	agents, _, err := agentdecl.Load(w.env, Builtin(), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	w.agents = map[string]*agentdecl.Agent{}
	for _, a := range agents {
		w.agents[a.ID()] = a
	}
	return w
}

func (w *world) manager() *localhost.Manager {
	m := localhost.New(w.env, w.t.TempDir())
	m.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	return m
}

func (w *world) path(rel string) string { return filepath.Join(w.env.Home, filepath.FromSlash(rel)) }

func (w *world) write(rel, body string) string {
	w.t.Helper()
	p := w.path(rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		w.t.Fatal(err)
	}
	return p
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func val(t *testing.T, p, format, key string) string {
	t.Helper()
	raw, ok, err := agentdecl.Read(p, format, key)
	if err != nil {
		t.Fatalf("%s %s: %v", p, key, err)
	}
	if !ok {
		return "<absent>"
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// agentCase 是一个 Agent 的 fixture 测试：真实格式的配置（带注释、BOM、CRLF 的变体），接入后应该有的值，
// 用户自己的键（接入、换模型、同步、断开后都还在，docs/m2/02-lessons.md §5 第 4 条）。
type agentCase struct {
	id   string
	file string // 主配置文件（相对主目录）
	// absentFile 是文件原本不存在时 birdie 新建的那个（OpenCode：用户有 opencode.jsonc 就写它，都没有时新建
	// opencode.json）；空时同 file
	absentFile string
	format     string
	before     string // 接入前的内容；"" 表示文件不存在
	// want 是接入（模型 up/fast）之后主配置里的键值；{{url}} 是推理地址
	want map[string]string
	// user 是用户自己的键：接入、换模型、断开之后都要还是这个值
	user map[string]string
	// model 是主模型字段
	model string
	// modelValue 是模型 m 写进去的样子
	modelValue func(m string) string
}

var cases = []agentCase{
	{
		id: "claude-code", file: ".claude/settings.json", format: "json",
		before: "\xef\xbb\xbf{\r\n  \"$schema\": \"https://json.schemastore.org/claude-code-settings.json\",\r\n  \"permissions\": {\r\n    \"allow\": [\"Bash(git status)\"],\r\n    \"deny\": []\r\n  },\r\n  \"env\": {\r\n    \"ANTHROPIC_AUTH_TOKEN\": \"sk-ant-own-0123456789\",\r\n    \"DISABLE_TELEMETRY\": \"1\"\r\n  },\r\n  \"hooks\": {\"Stop\": [{\"hooks\": [{\"type\": \"command\", \"command\": \"say done\"}]}]},\r\n  \"model\": \"opus\"\r\n}\r\n",
		want: map[string]string{"env.ANTHROPIC_BASE_URL": "{{url}}", "env.ANTHROPIC_MODEL": "up/fast", "env.ANTHROPIC_DEFAULT_HAIKU_MODEL": "up/fast",
			"env.ANTHROPIC_DEFAULT_SONNET_MODEL": "up/fast", "env.ANTHROPIC_DEFAULT_OPUS_MODEL": "up/fast", "env.ANTHROPIC_DEFAULT_FABLE_MODEL": "up/fast",
			"env.ANTHROPIC_SMALL_FAST_MODEL": "up/fast", "env.CLAUDE_CODE_SUBAGENT_MODEL": "up/fast"},
		user:       map[string]string{"env.DISABLE_TELEMETRY": "1", "model": "opus", "permissions.allow": `["Bash(git status)"]`},
		model:      "env.ANTHROPIC_MODEL",
		modelValue: func(m string) string { return m },
	},
	{
		id: "codex", file: ".codex/config.toml", format: "toml",
		before: "# my codex\nmodel = \"gpt-5.5\"\nmodel_reasoning_effort = \"high\"\napproval_policy = \"on-request\"\n\n[projects.\"/Users/u/work\"]\ntrust_level = \"trusted\"\n\n[mcp_servers.docs]\ncommand = \"npx\"\nargs = [\"-y\", \"docs-mcp\"]\n",
		want: map[string]string{"model_provider": "birdie", "model": "up/fast", "model_providers.birdie.base_url": "{{url}}/v1",
			"model_providers.birdie.wire_api": "responses", "model_providers.birdie.name": "birdie", "model_catalog_json": "{{codexcatalog}}"},
		user:       map[string]string{"model_reasoning_effort": "high", "approval_policy": "on-request", "mcp_servers.docs.command": "npx"},
		model:      "model",
		modelValue: func(m string) string { return m },
	},
	{
		id: "opencode", file: ".config/opencode/opencode.jsonc", absentFile: ".config/opencode/opencode.json", format: "jsonc",
		before: "{\n  // my OpenCode\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"theme\": \"tokyonight\",\n  \"provider\": {\n    \"anthropic\": {\"options\": {\"apiKey\": \"sk-own-abcdefgh\"}},\n  },\n  \"model\": \"anthropic/claude-sonnet\",\n}\n",
		want: map[string]string{"model": "birdie/up/fast", "provider.birdie.options.baseURL": "{{url}}/v1", "provider.birdie.npm": "@ai-sdk/openai-compatible",
			"provider.birdie.models.up/fast.name": "up/fast"},
		user:       map[string]string{"theme": "tokyonight", "provider.anthropic.options.apiKey": "sk-own-abcdefgh"},
		model:      "model",
		modelValue: func(m string) string { return "birdie/" + m },
	},
	{
		id: "agy", file: ".gemini/antigravity-cli/birdie-settings.json", format: "json",
		want: map[string]string{"modelProvider": "gemini", "model": "birdie/up/fast",
			"customModelsConfig.customModels.birdie/up/fast.modelName": "up/fast"},
		model:      "model",
		modelValue: func(m string) string { return "birdie/" + m },
	},
}

func (c agentCase) expect(w *world, s string) string {
	s = strings.ReplaceAll(s, "{{url}}", w.d.InferenceURL())
	return strings.ReplaceAll(s, "{{codexcatalog}}", filepath.Join(w.env.Home, ".codex", "birdie-models.json"))
}

// 每个 Agent：接入后配置里是该有的值、用户的键都在；换模型；期间没人动过时断开逐字节还原（包括文件原本
// 不存在）；期间用户加了键时断开只少了 birdie 的键；漂移（被换成别的）。§7.4 末尾和 §9 的要求。
func TestAgents(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			a := w.agents[c.id]
			m := w.manager()
			for _, variant := range []string{"as given", "absent"} {
				before := c.before
				if variant == "absent" {
					before = ""
				}
				p := w.path(c.file)
				os.RemoveAll(filepath.Dir(p))
				if variant == "absent" && c.absentFile != "" {
					p = w.path(c.absentFile)
				}
				if before != "" {
					w.write(c.file, before)
				}
				res, err := m.Connect(ctx, w.cl, a, "up/fast")
				if err != nil {
					t.Fatalf("%s: connect: %v", variant, err)
				}
				for k, want := range c.want {
					got := val(t, p, c.format, strings.ReplaceAll(k, "/", "/"))
					if strings.Contains(k, "models.") {
						got = gjsonish(t, p, k)
					}
					if got != c.expect(w, want) {
						t.Errorf("%s: %s = %s, want %s", variant, k, got, c.expect(w, want))
					}
				}
				if before != "" {
					for k, want := range c.user {
						if got := val(t, p, c.format, k); got != want {
							t.Errorf("%s: the user's %s = %s after connect", variant, k, got)
						}
					}
				}
				if _, err := m.ChangeModel(ctx, w.cl, a, "up/slow"); err != nil {
					t.Fatal(err)
				}
				if got := val(t, p, c.format, c.model); got != c.modelValue("up/slow") {
					t.Errorf("%s: model after change: %s", variant, got)
				}
				if st := check(t, w, m, a); st.Drift != localhost.DriftNone || st.Model != "up/slow" {
					t.Fatalf("%s: status %+v", variant, st)
				}
				if c.id == "agy" {
					if res.Launch == nil || strings.Join(res.Launch, " ") != "agy --settings "+p+" --model birdie/up/fast" {
						t.Errorf("launch: %q", res.Launch)
					}
				}
				dr, err := m.Disconnect(ctx, w.cl, a)
				if err != nil {
					t.Fatal(err)
				}
				if !dr.Restored || read(t, p) != before {
					t.Errorf("%s: not byte for byte after disconnect:\n%q\nwant\n%q", variant, read(t, p), before)
				}
				if before == "" {
					if _, err := os.Stat(p); !os.IsNotExist(err) {
						t.Errorf("%s: a file that did not exist is still there", variant)
					}
				}
			}
			if c.before == "" {
				return
			}
			// 期间用户改过（加了一个键）：只少了 birdie 的键
			p := w.write(c.file, c.before)
			if _, err := m.Connect(ctx, w.cl, a, "up/fast"); err != nil {
				t.Fatal(err)
			}
			switch c.format {
			case "toml":
				edit.SetTOMLTop(p, edit.KV{Path: "sandbox_mode", Value: "workspace-write"})
			default:
				edit.SetJSON(p, edit.KV{Path: "addedByUser", Value: "yes"})
			}
			// 漂移：模型被 Agent 自己换掉
			switch c.format {
			case "toml":
				edit.SetTOMLTop(p, edit.KV{Path: c.model, Value: "o3"})
			default:
				edit.SetJSON(p, edit.KV{Path: c.model, Value: "o3"})
			}
			if st := check(t, w, m, a); st.Drift != localhost.DriftReplaced {
				t.Errorf("drift after the model was replaced: %+v", st)
			}
			if _, err := m.Disconnect(ctx, w.cl, a); err != nil {
				t.Fatal(err)
			}
			for k, want := range c.user {
				if got := val(t, p, c.format, k); got != want {
					t.Errorf("the user's %s = %s after disconnect", k, got)
				}
			}
			added := map[string]string{"toml": "sandbox_mode"}[c.format]
			if added == "" {
				added = "addedByUser"
			}
			if got := val(t, p, c.format, added); got == "<absent>" {
				t.Errorf("the key the user added is gone")
			}
			for k := range c.want {
				if k == c.model {
					continue // 被 Agent 换掉的模型按 stash 放回原值
				}
				if got := val(t, p, c.format, k); got != "<absent>" && !strings.Contains(k, "models.") {
					if orig := val(t, w.write("orig."+c.format, c.before), c.format, k); got != orig {
						t.Errorf("birdie's %s left after disconnect: %s", k, got)
					}
				}
			}
		})
	}
}

// gjsonish 读 JSON 里一个带斜杠的键路径：模型 id 里有 /，路径的写法是 models.up/fast.name。
func gjsonish(t *testing.T, p, k string) string {
	t.Helper()
	b, _ := os.ReadFile(p)
	var doc any
	if err := json.Unmarshal(jsonc.ToJSON(edit.TrimBOM(b)), &doc); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	// 按 "." 分开，但 up/fast、birdie/up/fast 这种段落原样
	parts := strings.Split(k, ".")
	cur := doc
	for _, part := range parts {
		mm, ok := cur.(map[string]any)
		if !ok {
			return "<absent>"
		}
		if cur, ok = mm[part]; !ok {
			return "<absent>"
		}
	}
	if s, ok := cur.(string); ok {
		return s
	}
	out, _ := json.Marshal(cur)
	return string(out)
}

func check(t *testing.T, w *world, m *localhost.Manager, a *agentdecl.Agent) localhost.Status {
	t.Helper()
	ctx := context.Background()
	info, err := w.cl.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := w.cl.Models(ctx)
	keys, _ := w.cl.Keys(ctx)
	return m.Check(a, true, &info, list, keys)
}

// Codex 的模型目录：每个模型一项，带 Codex 要求的字段；config.toml 的 model_catalog_json 指向它。
// Claude Code 的 CLAUDE_CONFIG_DIR、Codex 的 CODEX_HOME 把文件挪到变量指定的目录（可以在主目录外）。
func TestCodexCatalogAndDirVars(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	codexHome := t.TempDir()
	w.vars["CODEX_HOME"] = codexHome
	m := w.manager()
	if _, err := m.Connect(ctx, w.cl, w.agents["codex"], "up/fast"); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(codexHome, "config.toml")
	catalog := filepath.Join(codexHome, "birdie-models.json")
	if got := val(t, cfg, "toml", "model_catalog_json"); got != catalog {
		t.Fatalf("model_catalog_json = %s", got)
	}
	var doc struct {
		Models []map[string]any `json:"models"`
	}
	b, _ := os.ReadFile(catalog)
	if err := json.Unmarshal(b, &doc); err != nil || len(doc.Models) != 2 {
		t.Fatalf("catalog: %v %d", err, len(doc.Models))
	}
	for _, field := range []string{"slug", "display_name", "base_instructions", "supported_reasoning_levels", "shell_type", "visibility",
		"supports_parallel_tool_calls", "supports_reasoning_summaries", "effective_context_window_percent", "truncation_policy", "input_modalities"} {
		if _, ok := doc.Models[0][field]; !ok {
			t.Errorf("catalog entry lacks %s", field)
		}
	}
	if fi, _ := os.Stat(catalog); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("catalog mode %v", fi.Mode())
	}
	if _, err := os.Stat(w.path(".codex")); err == nil {
		t.Error("wrote into ~/.codex with CODEX_HOME set")
	}
	if dr, err := m.Disconnect(ctx, w.cl, w.agents["codex"]); err != nil || !dr.Restored {
		t.Fatalf("disconnect: %+v %v", dr, err)
	}
	if _, err := os.Stat(catalog); !os.IsNotExist(err) {
		t.Error("the catalog birdie owned is still there")
	}

	claudeDir := t.TempDir()
	w.vars["CLAUDE_CONFIG_DIR"] = claudeDir
	if _, err := m.Connect(ctx, w.cl, w.agents["claude-code"], "up/fast"); err != nil {
		t.Fatal(err)
	}
	if got := val(t, filepath.Join(claudeDir, "settings.json"), "json", "env.ANTHROPIC_MODEL"); got != "up/fast" {
		t.Fatalf("CLAUDE_CONFIG_DIR: %s", got)
	}
	m.Disconnect(ctx, w.cl, w.agents["claude-code"])
}

// agy：不碰用户自己的 settings.json；birdie.env 是 0600，key 不在命令行上；启动命令读 env 文件后真的
// 把两个变量交给 agy（用一个假的 agy 打印它们）。
func TestAgyLaunch(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	own := w.write(".gemini/antigravity-cli/settings.json", "{\"model\": \"gemini-3-pro\"}\n")
	m := w.manager()
	res, err := m.Connect(ctx, w.cl, w.agents["agy"], "up/fast")
	if err != nil {
		t.Fatal(err)
	}
	if read(t, own) != "{\"model\": \"gemini-3-pro\"}\n" {
		t.Fatal("the user's settings.json changed")
	}
	envFile := m.EnvFile(w.agents["agy"])
	if envFile != w.path(".gemini/antigravity-cli/birdie.env") {
		t.Fatalf("env file %s", envFile)
	}
	if fi, _ := os.Stat(envFile); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("birdie.env mode %v", fi.Mode())
	}
	line := localhost.LaunchLine(res.Launch, envFile, "posix")
	if strings.Contains(line, "bk-") {
		t.Fatalf("the key is on the command line: %s", line)
	}
	if runtime.GOOS != "windows" {
		bin := t.TempDir()
		os.WriteFile(filepath.Join(bin, "agy"), []byte("#!/bin/sh\necho \"url=$GOOGLE_GEMINI_BASE_URL key=${GEMINI_API_KEY%${GEMINI_API_KEY#bk-}} args=$*\"\n"), 0o755)
		cmd := exec.Command("sh", "-c", line)
		cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "url="+w.d.InferenceURL()+" key=bk- args=--settings") {
			t.Fatalf("launch line %q: %v\n%s", line, err, out)
		}
	}
	if ps := localhost.LaunchLine(res.Launch, envFile, "powershell"); !strings.Contains(ps, "Get-Content") || strings.Contains(ps, "bk-") {
		t.Errorf("powershell line: %s", ps)
	}
	if _, err := m.Disconnect(ctx, w.cl, w.agents["agy"]); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{envFile, w.path(".gemini/antigravity-cli/birdie-settings.json")} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s left", f)
		}
	}
	if read(t, own) != "{\"model\": \"gemini-3-pro\"}\n" {
		t.Fatal("the user's settings.json changed")
	}
}
