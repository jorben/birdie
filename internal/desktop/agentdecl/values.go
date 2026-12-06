package agentdecl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jorben/birdie/pkg/agentdecl"
)

// Model 是 modelList 模板里一个模型的变量（{{model.*}}），取自实例的 /api/v1/models。
type Model struct {
	ID        string
	Name      string
	Context   int
	MaxOutput int
	Efforts   []string
	// Input 是输入模态（text、image）
	Input []string
}

// Vars 是渲染模板用的值。
type Vars struct {
	// Origin 是不带后缀的推理地址（http://127.0.0.1:3525）；{{endpoint}} 是它加上协议的后缀
	Origin       string
	APIKey       string
	Model        string
	InstanceName string
	Models       []Model
}

var varRE = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)

// scalars 是这份声明在 vars 下的标量变量。
func scalars(d *agentdecl.Decl, v Vars) map[string]string {
	return map[string]string{
		"endpoint":     strings.TrimSuffix(v.Origin, "/") + agentdecl.Suffix(d.Protocol),
		"origin":       strings.TrimSuffix(v.Origin, "/"),
		"apiKey":       v.APIKey,
		"model":        v.Model,
		"instanceName": v.InstanceName,
	}
}

// renderString 把模板字符串里的变量换掉。整个字符串只是一个变量、而变量的值不是字符串（上下文窗口、
// 推理档位）时返回那个类型的值，所以 "{{model.context}}" 写进文件是数字。
func renderString(s string, vals map[string]any) (any, error) {
	if m := varRE.FindStringSubmatchIndex(s); m != nil && m[0] == 0 && m[1] == len(s) {
		name := s[m[2]:m[3]]
		v, ok := vals[name]
		if !ok {
			return nil, fmt.Errorf("unknown template variable {{%s}}", name)
		}
		return v, nil
	}
	var err error
	out := varRE.ReplaceAllStringFunc(s, func(tok string) string {
		name := varRE.FindStringSubmatch(tok)[1]
		v, ok := vals[name]
		if !ok {
			err = fmt.Errorf("unknown template variable {{%s}}", name)
			return tok
		}
		switch x := v.(type) {
		case string:
			return x
		default:
			b, _ := json.Marshal(x)
			return string(b)
		}
	})
	return out, err
}

// renderJSON 渲染一个 JSON 模板：对象的键按原来的顺序，每个字符串都当作模板。
func renderJSON(tmpl json.RawMessage, vals map[string]any) (json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(tmpl))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := renderValue(dec, &buf, vals); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func renderValue(dec *json.Decoder, out *bytes.Buffer, vals map[string]any) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			out.WriteByte('{')
			first := true
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return err
				}
				if !first {
					out.WriteByte(',')
				}
				first = false
				kb, _ := json.Marshal(k)
				out.Write(kb)
				out.WriteByte(':')
				if err := renderValue(dec, out, vals); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
			out.WriteByte('}')
		case '[':
			out.WriteByte('[')
			first := true
			for dec.More() {
				if !first {
					out.WriteByte(',')
				}
				first = false
				if err := renderValue(dec, out, vals); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
			out.WriteByte(']')
		}
	case string:
		v, err := renderString(t, vals)
		if err != nil {
			return err
		}
		b, err := marshal(v)
		if err != nil {
			return err
		}
		out.Write(b)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return err
		}
		out.Write(b)
	}
	return nil
}

// marshal 是不转义 HTML 字符的 json.Marshal（写进用户的配置里的 & 和 < 原样保留）。
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func modelVals(base map[string]string, m Model) map[string]any {
	vals := make(map[string]any, len(base)+5)
	for k, v := range base {
		vals[k] = v
	}
	name := m.Name
	if name == "" {
		name = m.ID
	}
	efforts := m.Efforts
	if efforts == nil {
		efforts = []string{}
	}
	vals["model.id"] = m.ID
	vals["model.name"] = name
	vals["model.context"] = m.Context
	vals["model.maxOutput"] = m.MaxOutput
	vals["model.efforts"] = efforts
	vals["model.images"] = slices.Contains(m.Input, "image")
	return vals
}

// Render 是一个字段在 vars 下要写的值（JSON）。files 是各文件解析后的路径（{{file:N}}）。
// 生成器的字段由 Plan 另外处理。
func Render(d *agentdecl.Decl, f agentdecl.Field, v Vars, files []string) (json.RawMessage, error) {
	base := scalars(d, v)
	for i, p := range files {
		base[fmt.Sprintf("file:%d", i)] = p
	}
	vals := make(map[string]any, len(base))
	for k, s := range base {
		vals[k] = s
	}
	if f.Kind == "modelList" {
		var items []json.RawMessage
		var keys []string
		mapKey := f.MapKey
		if mapKey == "" {
			mapKey = "{{model.id}}"
		}
		for _, m := range v.Models {
			vals := modelVals(base, m)
			item, err := renderJSON(f.Each, vals)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Key, err)
			}
			k, err := renderString(mapKey, vals)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f.Key, err)
			}
			ks, _ := k.(string)
			items = append(items, item)
			keys = append(keys, ks)
		}
		var b bytes.Buffer
		if f.Shape == "map" {
			b.WriteByte('{')
			for i, item := range items {
				if i > 0 {
					b.WriteByte(',')
				}
				kb, _ := marshal(keys[i])
				b.Write(kb)
				b.WriteByte(':')
				b.Write(item)
			}
			b.WriteByte('}')
		} else {
			b.WriteByte('[')
			for i, item := range items {
				if i > 0 {
					b.WriteByte(',')
				}
				b.Write(item)
			}
			b.WriteByte(']')
		}
		return b.Bytes(), nil
	}
	out, err := renderJSON(f.Value, vals)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.Key, err)
	}
	return out, nil
}

// RenderLaunch 是 launch 方式的启动命令：模板里的 {{file:N}} 是第 N 个文件解析后的路径。
func RenderLaunch(d *agentdecl.Decl, v Vars, files []string) ([]string, error) {
	vals := map[string]any{}
	for k, s := range scalars(d, v) {
		vals[k] = s
	}
	for i, p := range files {
		vals[fmt.Sprintf("file:%d", i)] = p
	}
	out := make([]string, len(d.Launch))
	for i, a := range d.Launch {
		r, err := renderString(a, vals)
		if err != nil {
			return nil, err
		}
		s, ok := r.(string)
		if !ok {
			b, _ := json.Marshal(r)
			s = string(b)
		}
		out[i] = s
	}
	return out, nil
}

// Canonical 是 JSON 值的规范形式（紧凑、对象的键排序），用来比较两个值是不是同一个。
func Canonical(raw json.RawMessage) string {
	if raw == nil {
		return ""
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return string(raw)
	}
	b, _ := marshal(v) // encoding/json 按键排序输出 map
	return string(b)
}
