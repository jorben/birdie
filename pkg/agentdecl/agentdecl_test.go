package agentdecl

import (
	"errors"
	"strings"
	"testing"
)

const good = `{
  "schema": "birdie.agent/v0",
  "id": "example-cli",
  "name": "Example CLI",
  "protocol": "chat",
  "detect": {"bin": ["example"], "dir": ["~/.example"]},
  "connect": "config",
  "files": [{
    "path": "~/.example/config.json", "format": "json", "dirEnv": ["EXAMPLE_HOME"],
    "fields": [
      {"key": "api.baseUrl", "kind": "endpoint", "value": "{{endpoint}}"},
      {"key": "api.key", "kind": "secret", "value": "{{apiKey}}"},
      {"key": "api.model", "kind": "model", "value": "{{model}}"},
      {"key": "api.small", "kind": "model", "value": "{{model}}", "follows": "api.model"},
      {"key": "api.models", "kind": "modelList", "shape": "map", "each": {"name": "{{model.name}}", "limit": {"context": "{{model.context}}"}}},
      {"key": "telemetry", "kind": "fixed", "value": false}
    ]
  }],
  "notice": "restart"
}`

func TestParseGood(t *testing.T) {
	d, err := Parse([]byte("\xef\xbb\xbf" + good))
	if err != nil {
		t.Fatal(err)
	}
	if i, f := d.Primary(); i != 0 || f.Key != "api.model" {
		t.Fatalf("primary: %d %+v", i, f)
	}
	if Suffix("chat") != "/v1" || Suffix("anthropic") != "" {
		t.Fatal("suffix")
	}
}

// 看不懂的声明整份拒绝，每种一个用例（§9 的 agentdecl 一行的结构部分；路径的用例在引擎里）。
func TestParseRejects(t *testing.T) {
	cases := []struct {
		name, from, to, want string
		newer                bool
	}{
		{"unknown top-level field", `"notice": "restart"`, `"notice": "restart", "hooks": {}`, "unknown field", false},
		{"unknown field in a field", `"follows": "api.model"`, `"follows": "api.model", "run": "rm -rf"`, "unknown field", false},
		{"newer schema", `birdie.agent/v0`, `birdie.agent/v1`, "schema", true},
		{"unknown kind", `"kind": "fixed"`, `"kind": "command"`, "kind", true},
		{"unknown connect", `"connect": "config"`, `"connect": "plugin"`, "connect", true},
		{"unknown format", `"format": "json"`, `"format": "ini"`, "format", true},
		{"unknown protocol", `"protocol": "chat"`, `"protocol": "grpc"`, "protocol", true},
		{"unknown generator", `"kind": "fixed", "value": false`, `"kind": "fixed", "generator": "shell"`, "generator", true},
		{"unknown template variable", `{{apiKey}}`, `{{env.HOME}}`, "template variable", true},
		{"model var outside a list", `"value": "{{model}}"}`, `"value": "{{model.name}}"}`, "template variable", true},
		{"bad id", `"example-cli"`, `"Example CLI"`, "id", false},
		{"bin with a path", `["example"]`, `["/bin/sh"]`, "bare executable", false},
		{"no model field", `"kind": "model", "value": "{{model}}"}`, `"kind": "fixed", "value": "{{model}}"}`, "", false},
		{"two keys the same", `"key": "telemetry"`, `"key": "api.key"`, "twice", false},
		{"no secret", `"kind": "secret"`, `"kind": "fixed"`, "kind secret", false},
		{"bad shape", `"shape": "map"`, `"shape": "set"`, "shape", false},
		{"bad dirEnv", `["EXAMPLE_HOME"]`, `["example home"]`, "variable name", false},
		{"key outside a secret field", `"kind": "model", "value": "{{model}}"}`, `"kind": "model", "value": "{{model}} {{apiKey}}"}`, "secret field", false},
		{"secret without the key", `"kind": "secret", "value": "{{apiKey}}"`, `"kind": "secret", "value": "sk-fixed"`, "{{apiKey}}", false},
	}
	for _, c := range cases {
		src := strings.Replace(good, c.from, c.to, 1)
		if src == good {
			t.Fatalf("%s: the case changes nothing", c.name)
		}
		_, err := Parse([]byte(src))
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if c.want != "" && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		var se *SchemaError
		if c.newer != errors.As(err, &se) {
			t.Errorf("%s: SchemaError %v, want %v: %v", c.name, !c.newer, c.newer, err)
		}
	}
}

func TestTrailingValue(t *testing.T) {
	if _, err := Parse([]byte(good + " {}")); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Fatalf("%v", err)
	}
}

func TestLaunch(t *testing.T) {
	src := `{"schema": "birdie.agent/v0", "id": "agy", "name": "agy", "protocol": "gemini",
	  "detect": {"bin": ["agy"]}, "connect": "launch",
	  "files": [
	    {"path": "~/.gemini/birdie.env", "format": "env", "owned": true, "fields": [
	      {"key": "GOOGLE_GEMINI_BASE_URL", "kind": "endpoint", "value": "{{endpoint}}"},
	      {"key": "GEMINI_API_KEY", "kind": "secret", "value": "{{apiKey}}"}]},
	    {"path": "~/.gemini/birdie-settings.json", "format": "json", "owned": true, "fields": [
	      {"key": "model", "kind": "model", "value": "{{model}}"}]}
	  ],
	  "launch": ["agy", "--settings", "{{file:1}}", "--model", "{{model}}"]}`
	if _, err := Parse([]byte(src)); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(strings.Replace(src, "{{file:1}}", "{{file:2}}", 1))); err == nil {
		t.Fatal("{{file:2}} with two files")
	}
	if _, err := Parse([]byte(strings.Replace(src, `"connect": "launch"`, `"connect": "config"`, 1))); err == nil {
		t.Fatal("launch with connect config")
	}
}
