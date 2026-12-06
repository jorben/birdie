// Package agentdecl 是 Agent 声明的类型定义和结构校验（D37，docs/m2/01-plan.md §7.2）：纯数据，只依赖
// 标准库，写声明的人对照它。执行声明的引擎（路径解析、读写、stash、漂移）在桌面端的
// internal/desktop/agentdecl。
//
// 一份声明说明“在哪些文件、用哪种格式、把哪些键写成什么”：
//
//	{
//	  "schema": "birdie.agent/v0",
//	  "id": "example-cli",
//	  "name": "Example CLI",
//	  "protocol": "chat",
//	  "detect": {"bin": ["example"], "dir": ["~/.example"]},
//	  "connect": "config",
//	  "files": [{
//	    "path": "~/.example/config.json", "format": "json", "dirEnv": ["EXAMPLE_HOME"],
//	    "fields": [
//	      {"key": "api.baseUrl", "kind": "endpoint", "value": "{{endpoint}}"},
//	      {"key": "api.key",     "kind": "secret",   "value": "{{apiKey}}"},
//	      {"key": "api.model",   "kind": "model",    "value": "{{model}}"}
//	    ]
//	  }],
//	  "notice": "restart"
//	}
//
// 看不懂的声明整份拒绝（未知的字段、kind、connect、format、模板变量，或 schema 比这里新），不做部分执行。
package agentdecl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Schema 是这个版本认识的声明格式。
const Schema = "birdie.agent/v0"

// Decl 是一份 Agent 声明。
type Decl struct {
	Schema string `json:"schema"`
	// ID 是 Agent 的标识：小写字母、数字和连字符，2–40 个字符。签发的 API Key 名字由它而来
	// （非内置声明加 ext- 前缀，§7.2）。
	ID   string `json:"id"`
	Name string `json:"name"`
	// Protocol 决定 {{endpoint}} 的值：推理地址加这种协议的客户端惯用的后缀。
	Protocol string `json:"protocol"`
	Detect   Detect `json:"detect"`
	// Connect 是接入方式：config（改 Agent 的配置文件）或 launch（在它的目录里写 birdie 自己的文件，
	// 接入的结果是一条启动命令）。
	Connect string `json:"connect"`
	Files   []File `json:"files"`
	// Launch 是 launch 方式的启动命令模板（每个元素一个参数），例如 ["agy", "--settings", "{{file:1}}"]。
	Launch []string `json:"launch,omitempty"`
	// Notice 是改完配置之后要提示的：restart 表示要重启那个 Agent；none 不提示。
	Notice string `json:"notice,omitempty"`
}

// Detect 判断本机装没装这个 Agent：PATH 里有任何一个可执行文件，或者任何一个目录存在。
type Detect struct {
	Bin []string `json:"bin,omitempty"`
	Dir []string `json:"dir,omitempty"`
	// Version 是查版本的方式：引擎用固定的参数（--version）运行 Bin 里第一个找到的，声明不能给参数。
	// false 时不查（有的 Agent 的 --version 很慢或者会启动界面）。默认 true。
	Version *bool `json:"version,omitempty"`
}

// File 是要动的一个文件。
type File struct {
	// Path 是文件的位置，以 ~/、${XDG_CONFIG_HOME}/、${APPDATA}/ 或 DirEnv 里的一个变量开头，不能含 ..。
	// Paths 按平台给不同的值（darwin、linux、windows），有对应平台时优先于 Path。
	Path  string            `json:"path,omitempty"`
	Paths map[string]string `json:"paths,omitempty"`
	// Alt 是同一个文件的其他可能的名字（OpenCode 的 opencode.json / opencode.jsonc）：已经存在的那个优先，
	// 都不存在时用 Path。
	Alt []string `json:"alt,omitempty"`
	// Format 是 json、jsonc、toml、yaml、env。
	Format string `json:"format"`
	// DirEnv 是可以覆盖这个文件所在目录的环境变量（CLAUDE_CONFIG_DIR、CODEX_HOME），按顺序，第一个
	// 设了的生效：文件放在那个目录下，文件名不变。
	DirEnv []string `json:"dirEnv,omitempty"`
	// Owned 表示这个文件是 birdie 新建并独占的（launch 方式的 env 文件、设置文件）：断开时整个删除，
	// 写入时整个重写，权限 0600。
	Owned  bool    `json:"owned,omitempty"`
	Fields []Field `json:"fields"`
}

// Field 是一个要写的键。
type Field struct {
	// Key 是键的路径：json、jsonc、yaml 用点分隔（a.b.c），toml 用点分隔且最后一段之前是表名
	// （model_providers.birdie.base_url 写在 [model_providers.birdie] 表里；没有点就是顶层键），
	// env 是变量名。键里的点用 \. 转义。
	Key  string `json:"key"`
	Kind string `json:"kind"`
	// Value 是值的模板（字符串）。fixed 也可以是任意 JSON 值（数字、布尔、对象）。modelList 不用它。
	Value json.RawMessage `json:"value,omitempty"`
	// Follows 是次要字段：跟随主模型（kind 为 model 的那个字段）。值的模板通常也是 {{model}}。
	Follows string `json:"follows,omitempty"`
	// Each、Shape 只用于 modelList：每个模型一项的模板，shape 是 array（数组）或 map（以模型 id 为键的对象）。
	Each  json.RawMessage `json:"each,omitempty"`
	Shape string          `json:"shape,omitempty"`
	// MapKey 是 shape 为 map 时每一项的键的模板，默认 "{{model.id}}"（agy 的 "birdie/{{model.id}}"）。
	MapKey string `json:"mapKey,omitempty"`
	// Generator 是模板表达不了的值的具名生成器（目前只有 codex-model-catalog）。生成器实现在桌面端的
	// Go 代码里，声明不能自带代码。
	Generator string `json:"generator,omitempty"`
}

// 取值。
var (
	Protocols = []string{"chat", "responses", "anthropic", "gemini"}
	Connects  = []string{"config", "launch"}
	Formats   = []string{"json", "jsonc", "toml", "yaml", "env"}
	Kinds     = []string{"endpoint", "secret", "model", "modelList", "fixed"}
	Shapes    = []string{"array", "map"}
	Notices   = []string{"", "restart", "none"}
	// Generators 是这个版本的桌面端实现了的生成器。
	Generators = []string{"codex-model-catalog"}
	Platforms  = []string{"darwin", "linux", "windows"}
)

// 模板变量。{{model.*}} 只能出现在 modelList 的 each 里；{{file:N}} 是第 N 个文件解析后的路径（从 0 数），
// 用在 launch 和字段的值里（Codex 的 model_catalog_json 指向 birdie 写的模型目录文件）。
var (
	Vars      = []string{"endpoint", "origin", "apiKey", "model", "instanceName"}
	ModelVars = []string{"model.id", "model.name", "model.context", "model.maxOutput", "model.efforts", "model.images"}
)

var (
	idRE  = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
	varRE = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
	envRE = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

// Parse 严格解析一份声明：不认识的字段、多余的内容都报错。然后 Validate。
func Parse(b []byte) (*Decl, error) {
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))))
	dec.DisallowUnknownFields()
	var d Decl
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("agent declaration: %w", err)
	}
	if dec.More() {
		return nil, errors.New("agent declaration: more than one JSON value")
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

// SchemaError：声明的格式比这个版本新，或者用了这个版本没有的东西。界面提示“需要更新桌面端”。
type SchemaError struct{ Msg string }

func (e *SchemaError) Error() string {
	return "agent declaration: " + e.Msg + " (a newer birdie may understand it)"
}

// Validate 检查声明的结构：取值、必填项、模板变量用得对不对。路径落在哪里由引擎在加载和每次读写前检查。
func (d *Decl) Validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	newer := func(format string, a ...any) { errs = append(errs, &SchemaError{fmt.Sprintf(format, a...)}) }
	switch {
	case d.Schema == "":
		bad("schema is missing")
	case d.Schema != Schema:
		newer("schema %q is not %q", d.Schema, Schema)
	}
	if !idRE.MatchString(d.ID) {
		bad("id %q: want 2-40 lower-case letters, digits and hyphens, starting with a letter", d.ID)
	}
	if strings.TrimSpace(d.Name) == "" {
		bad("name is missing")
	}
	if !slices.Contains(Protocols, d.Protocol) {
		newer("protocol %q is not one of %s", d.Protocol, strings.Join(Protocols, ", "))
	}
	if !slices.Contains(Connects, d.Connect) {
		newer("connect %q is not one of %s", d.Connect, strings.Join(Connects, ", "))
	}
	if !slices.Contains(Notices, d.Notice) {
		newer("notice %q is not restart or none", d.Notice)
	}
	if len(d.Detect.Bin) == 0 && len(d.Detect.Dir) == 0 {
		bad("detect needs a bin or a dir")
	}
	for _, b := range d.Detect.Bin {
		if b == "" || strings.ContainsAny(b, `/\`) {
			bad("detect.bin %q: want a bare executable name", b)
		}
	}
	if len(d.Files) == 0 {
		bad("files is empty")
	}
	models, secrets, endpoints := 0, 0, 0
	for i, f := range d.Files {
		where := fmt.Sprintf("files[%d]", i)
		if f.Path == "" && len(f.Paths) == 0 {
			bad("%s: path is missing", where)
		}
		for p := range f.Paths {
			if !slices.Contains(Platforms, p) {
				bad("%s.paths: unknown platform %q", where, p)
			}
		}
		if !slices.Contains(Formats, f.Format) {
			newer("%s: format %q is not one of %s", where, f.Format, strings.Join(Formats, ", "))
		}
		for _, v := range f.DirEnv {
			if !envRE.MatchString(v) {
				bad("%s.dirEnv: %q is not a variable name", where, v)
			}
		}
		if len(f.Fields) == 0 {
			bad("%s: fields is empty", where)
		}
		seen := map[string]bool{}
		for j, fl := range f.Fields {
			fw := fmt.Sprintf("%s.fields[%d]", where, j)
			if fl.Key == "" {
				bad("%s: key is missing", fw)
			}
			if seen[fl.Key] {
				bad("%s: key %q appears twice", fw, fl.Key)
			}
			seen[fl.Key] = true
			if f.Format == "env" && !envRE.MatchString(fl.Key) {
				bad("%s: %q is not a variable name", fw, fl.Key)
			}
			if !slices.Contains(Kinds, fl.Kind) {
				newer("%s: kind %q is not one of %s", fw, fl.Kind, strings.Join(Kinds, ", "))
				continue
			}
			switch fl.Kind {
			case "model":
				models++
			case "secret":
				secrets++
			case "endpoint":
				endpoints++
			}
			if fl.Generator != "" {
				if !slices.Contains(Generators, fl.Generator) {
					newer("%s: generator %q is not one this birdie has", fw, fl.Generator)
				}
				if len(fl.Value) > 0 || len(fl.Each) > 0 {
					bad("%s: a generator takes no value or each", fw)
				}
				continue
			}
			if fl.Kind == "modelList" {
				if len(fl.Each) == 0 {
					bad("%s: modelList needs each", fw)
				}
				if !slices.Contains(Shapes, fl.Shape) {
					bad("%s: shape %q is not array or map", fw, fl.Shape)
				}
				if len(fl.Value) > 0 {
					bad("%s: modelList takes each, not value", fw)
				}
				checkVars(string(fl.Each), true, false, fw+".each", &errs)
				if fl.MapKey != "" {
					if fl.Shape != "map" {
						bad("%s: mapKey is for shape map", fw)
					}
					if !strings.Contains(fl.MapKey, "{{model.id}}") {
						bad("%s: mapKey must contain {{model.id}}", fw)
					}
					checkVars(fl.MapKey, true, false, fw+".mapKey", &errs)
				}
				continue
			}
			if len(fl.Each) > 0 || fl.Shape != "" || fl.MapKey != "" {
				bad("%s: each, shape and mapKey are for modelList", fw)
			}
			if len(fl.Value) == 0 {
				bad("%s: value is missing", fw)
				continue
			}
			var s string
			if json.Unmarshal(fl.Value, &s) != nil && fl.Kind != "fixed" {
				bad("%s: the value of a %s field is a string template", fw, fl.Kind)
			}
			checkVars(string(fl.Value), false, true, fw+".value", &errs)
			checkFiles(string(fl.Value), len(d.Files), fw+".value", &errs)
			// 明文 key 只进 secret 字段：别的字段会被同步时重写，而桌面端不保存明文，
			// 也不会把它显示在确认框里
			hasKey := strings.Contains(string(fl.Value), "apiKey")
			if fl.Kind == "secret" && !hasKey {
				bad("%s: a secret field's value uses {{apiKey}}", fw)
			}
			if fl.Kind != "secret" && hasKey {
				bad("%s: {{apiKey}} belongs in a secret field", fw)
			}
			if f.Format == "toml" && strings.Contains(fl.Key, `\.`) {
				bad("%s: a TOML key part cannot hold a dot", fw)
			}
			if fl.Follows != "" && fl.Kind != "model" {
				bad("%s: only model fields follow", fw)
			}
		}
	}
	if models == 0 {
		bad("no field of kind model")
	}
	if endpoints == 0 && d.Connect == "config" {
		bad("no field of kind endpoint")
	}
	if secrets == 0 {
		bad("no field of kind secret")
	}
	// follows 指向同一份声明里的主模型字段（没有 follows 的 model 字段）
	primary := 0
	for _, f := range d.Files {
		for _, fl := range f.Fields {
			if fl.Kind == "model" && fl.Follows == "" {
				primary++
			}
		}
	}
	if models > 0 && primary != 1 {
		bad("want exactly one primary model field (kind model without follows), have %d", primary)
	}
	if d.Connect == "launch" {
		if len(d.Launch) == 0 {
			bad("launch needs a command")
		}
		for i, a := range d.Launch {
			checkVars(a, false, true, fmt.Sprintf("launch[%d]", i), &errs)
			checkFiles(a, len(d.Files), fmt.Sprintf("launch[%d]", i), &errs)
			if strings.Contains(a, "apiKey") {
				bad("launch[%d]: the key goes in a secret field of a file, not on the command line", i)
			}
		}
	} else if len(d.Launch) > 0 {
		bad("launch is for connect launch")
	}
	return errors.Join(errs...)
}

// checkFiles 检查 {{file:N}} 指向存在的文件。
func checkFiles(s string, n int, where string, errs *[]error) {
	for _, m := range varRE.FindAllStringSubmatch(s, -1) {
		if num, ok := strings.CutPrefix(m[1], "file:"); ok {
			var k int
			if _, err := fmt.Sscanf(num, "%d", &k); err != nil || k < 0 || k >= n || fmt.Sprint(k) != num {
				*errs = append(*errs, fmt.Errorf("%s: {{%s}} names no file", where, m[1]))
			}
		}
	}
}

// checkVars 检查模板里的变量都认识。
func checkVars(s string, model, file bool, where string, errs *[]error) {
	for _, m := range varRE.FindAllStringSubmatch(s, -1) {
		v := m[1]
		switch {
		case slices.Contains(Vars, v):
		case model && slices.Contains(ModelVars, v):
		case file && strings.HasPrefix(v, "file:"):
		default:
			*errs = append(*errs, &SchemaError{fmt.Sprintf("%s: unknown template variable {{%s}}", where, v)})
		}
	}
}

// Primary 是主模型字段：所在的文件下标和字段。
func (d *Decl) Primary() (int, Field) {
	for i, f := range d.Files {
		for _, fl := range f.Fields {
			if fl.Kind == "model" && fl.Follows == "" {
				return i, fl
			}
		}
	}
	return -1, Field{}
}

// Suffix 是 {{endpoint}} 加在推理地址后面的部分：chat、responses 的客户端惯用 /v1，另两种不带。
func Suffix(protocol string) string {
	switch protocol {
	case "chat", "responses":
		return "/v1"
	default:
		return ""
	}
}
