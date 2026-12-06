package agentdecl

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jorben/birdie/pkg/agentdecl"
)

// Generator 生成模板表达不了的值（§7.2）。实现在桌面端的 Go 代码里，声明只能按名字引用。
type Generator func(v Vars) (json.RawMessage, error)

// Generators 是这个桌面端实现的生成器，名字和 pkg/agentdecl.Generators 一致（W8 填入）。
var Generators = map[string]Generator{}

// FieldWrite 是计划写进一个键的值。
type FieldWrite struct {
	Key   string
	Kind  string
	Value json.RawMessage
}

// FileWrite 是计划对一个文件做的写入。
type FileWrite struct {
	Index  int // 在声明的 files 里的下标
	Path   string
	Format string
	Owned  bool
	Fields []FieldWrite
}

// KVs 是交给 Write 的键值。
func (w FileWrite) KVs() []KV {
	out := make([]KV, len(w.Fields))
	for i, f := range w.Fields {
		out[i] = KV{Key: f.Key, Value: f.Value}
	}
	return out
}

// Plan 渲染 a 在 v 下要写的值。only 不为空时只算这些 kind 的字段（换模型只要 model，同步模型列表只要
// modelList）；生成器字段算作它的 kind。路径在这里重新解析和检查。
func Plan(env Env, a *Agent, v Vars, only ...string) ([]FileWrite, error) {
	files, err := a.Files(env)
	if err != nil {
		return nil, err
	}
	var out []FileWrite
	for i, f := range a.Decl.Files {
		w := FileWrite{Index: i, Path: files[i], Format: f.Format, Owned: f.Owned}
		for _, fl := range f.Fields {
			if len(only) > 0 && !contains(only, fl.Kind) {
				continue
			}
			var val json.RawMessage
			if fl.Generator != "" {
				g, ok := Generators[fl.Generator]
				if !ok {
					return nil, fmt.Errorf("%s: generator %q is not built into this birdie", fl.Key, fl.Generator)
				}
				if val, err = g(v); err != nil {
					return nil, fmt.Errorf("%s: %w", fl.Key, err)
				}
			} else if val, err = Render(a.Decl, fl, v, files); err != nil {
				return nil, err
			}
			w.Fields = append(w.Fields, FieldWrite{Key: fl.Key, Kind: fl.Kind, Value: val})
		}
		if len(w.Fields) > 0 {
			out = append(out, w)
		}
	}
	return out, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Change 是试写差异里的一行：确认框里显示的（§7.2）。
type Change struct {
	Path   string
	Key    string
	Kind   string
	Before string // 现在的值；不在时为空，Absent 为真
	After  string
	Absent bool
}

// Mask 是密钥在界面上的样子：只露出末尾 4 位。
func Mask(s string) string {
	if len(s) <= 8 {
		return "••••"
	}
	return "••••" + s[len(s)-4:]
}

// display 是 JSON 值给人看的样子：字符串去掉引号，其余原样。
func display(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// DryRun 是 a 在 v 下的试写差异：每个文件、每个键现在的值和要写的值。kind 为 secret 的两边都打码，
// fixed 的原样显示（它们最可能被拿来执行命令，确认时必须看见）。确认框里显示的和 Plan 实际写的是同一份。
func DryRun(env Env, a *Agent, v Vars) ([]Change, error) {
	plan, err := Plan(env, a, v)
	if err != nil {
		return nil, err
	}
	var out []Change
	for _, w := range plan {
		for _, f := range w.Fields {
			before, ok, err := Read(w.Path, w.Format, f.Key)
			if err != nil {
				return nil, err
			}
			c := Change{Path: w.Path, Key: f.Key, Kind: f.Kind, After: display(f.Value), Absent: !ok}
			if ok {
				c.Before = display(before)
			}
			if f.Kind == "secret" {
				c.After = Mask(c.After)
				if ok {
					c.Before = Mask(c.Before)
				}
			}
			out = append(out, c)
		}
	}
	return out, nil
}

// FormatDiff 把试写差异写成文本（--check-agent 和日志之外的地方用；日志里不写值）。
func FormatDiff(changes []Change) string {
	var b strings.Builder
	last := ""
	for _, c := range changes {
		if c.Path != last {
			fmt.Fprintf(&b, "%s\n", c.Path)
			last = c.Path
		}
		before := c.Before
		if c.Absent {
			before = "(absent)"
		}
		fmt.Fprintf(&b, "  %s [%s]\n    - %s\n    + %s\n", c.Key, c.Kind, before, c.After)
	}
	return b.String()
}

// Primary 是主模型字段现在的值（模型 id）；文件解析不了时返回错误。
func Primary(env Env, a *Agent) (string, bool, error) {
	files, err := a.Files(env)
	if err != nil {
		return "", false, err
	}
	i, f := a.Decl.Primary()
	if i < 0 {
		return "", false, nil
	}
	raw, ok, err := Read(files[i], a.Decl.Files[i].Format, f.Key)
	if err != nil || !ok {
		return "", ok, err
	}
	return ModelOf(f, display(raw)), true, nil
}

// ModelOf 从模型字段的值里取出模型 id：模板是 "birdie/{{model}}" 时去掉前后缀（OpenCode）。
// 值不是这个模板写出来的样子时原样返回（Agent 指向别处时，那就是它自己的模型）。
func ModelOf(f agentdecl.Field, value string) string {
	var tmpl string
	if json.Unmarshal(f.Value, &tmpl) != nil {
		return value
	}
	pre, post, ok := strings.Cut(tmpl, "{{model}}")
	if !ok || !strings.HasPrefix(value, pre) || !strings.HasSuffix(value, post) || len(value) < len(pre)+len(post) {
		return value
	}
	return value[len(pre) : len(value)-len(post)]
}

// Decl 的简称，方便调用方。
type Decl = agentdecl.Decl
