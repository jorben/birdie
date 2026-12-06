package agentdecl

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/gjson"
	"github.com/tidwall/jsonc"
	"gopkg.in/yaml.v3"

	"github.com/jorben/birdie/pkg/edit"
)

// 读写声明里的键。值一律用 JSON 表示（json.RawMessage）：读出来的转成 JSON，要写的从 JSON 转成文件的格式。
// 只碰声明里列出的键（§7.2），其余内容、注释、顺序、BOM、换行符由 pkg/edit 保留。

// ErrUnreadable：文件存在，但解析不了。读失败当作“未知”，不当作“没有”（docs/m1/03-lessons.md §1）：
// 调用方不能拿它当“这个键原来不存在”去还原。
type ErrUnreadable struct {
	Path string
	Err  error
}

func (e *ErrUnreadable) Error() string { return fmt.Sprintf("%s: cannot parse: %v", e.Path, e.Err) }
func (e *ErrUnreadable) Unwrap() error { return e.Err }

// readFile 读文件，去掉 BOM。不存在时返回 nil, nil。
func readFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return edit.TrimBOM(b), nil
}

// splitKey 按点分隔键路径，\. 是键里的点。
func splitKey(key string) []string {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(key); i++ {
		if key[i] == '\\' && i+1 < len(key) && key[i+1] == '.' {
			cur.WriteByte('.')
			i++
			continue
		}
		if key[i] == '.' {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(key[i])
	}
	return append(parts, cur.String())
}

// lookup 在解析出来的文档里按路径找值。
func lookup(doc any, parts []string) (any, bool) {
	cur := doc
	for _, p := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// Read 读 path 里的一个键：值（JSON）和它在不在。文件不存在时键不在；文件解析不了时返回 *ErrUnreadable。
func Read(path, format, key string) (json.RawMessage, bool, error) {
	b, err := readFile(path)
	if err != nil {
		return nil, false, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, false, nil
	}
	switch format {
	case "json", "jsonc":
		if !edit.ValidJSONC(b) {
			return nil, false, &ErrUnreadable{path, errors.New("invalid JSON")}
		}
		r := gjson.GetBytes(jsonc.ToJSON(b), key)
		if !r.Exists() {
			return nil, false, nil
		}
		return json.RawMessage(Canonical(json.RawMessage(r.Raw))), true, nil
	case "toml":
		var doc map[string]any
		if err := toml.Unmarshal(b, &doc); err != nil {
			return nil, false, &ErrUnreadable{path, err}
		}
		return found(lookup(doc, splitKey(key)))
	case "yaml":
		var doc any
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return nil, false, &ErrUnreadable{path, err}
		}
		return found(lookup(doc, splitKey(key)))
	case "env":
		v, ok := edit.GetEnvFile(path, key)
		if !ok {
			return nil, false, nil
		}
		raw, _ := marshal(v)
		return raw, true, nil
	}
	return nil, false, fmt.Errorf("unknown format %q", format)
}

func found(v any, ok bool) (json.RawMessage, bool, error) {
	if !ok {
		return nil, false, nil
	}
	raw, err := marshal(v)
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(Canonical(raw)), true, nil
}

// Valid 报告 path 能不能解析（不存在、空文件也算能）。写之前先查：pkg/edit 本身也会拒绝，这里给出更早、
// 更清楚的错误。
func Valid(path, format string) error {
	b, err := readFile(path)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return err
	}
	switch format {
	case "json", "jsonc":
		if !edit.ValidJSONC(b) {
			return &ErrUnreadable{path, errors.New("invalid JSON")}
		}
	case "toml":
		var doc map[string]any
		if err := toml.Unmarshal(b, &doc); err != nil {
			return &ErrUnreadable{path, err}
		}
	case "yaml":
		var doc any
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return &ErrUnreadable{path, err}
		}
	}
	return nil
}

// KV 是一个要写的键；Value 为 nil 表示删除这个键。
type KV struct {
	Key   string
	Value json.RawMessage
	// Prune 只用于删除（json、yaml）：删掉键之后，从它的上一级往上直到 Prune 这一级（含），
	// 变成空对象的也删掉。接入时 birdie 新建的上级（MissingAncestor）在断开时一起去掉，
	// 用户在里面另加了键的保留。
	Prune string
}

// MissingAncestor 是 key 的路径上第一个不存在的一级（\. 转义照旧）；key 本身就存在时返回 ""。
// 接入前记下它，断开时用作 KV.Prune。
func MissingAncestor(path, format, key string) (string, error) {
	if format != "json" && format != "jsonc" && format != "yaml" {
		return "", nil
	}
	parts := splitKey(key)
	for i := 1; i <= len(parts); i++ {
		sub := joinKey(parts[:i])
		if _, ok, err := Read(path, format, sub); err != nil {
			return "", err
		} else if !ok {
			return sub, nil
		}
	}
	return "", nil
}

func joinKey(parts []string) string {
	esc := make([]string, len(parts))
	for i, p := range parts {
		esc[i] = strings.ReplaceAll(p, ".", `\.`)
	}
	return strings.Join(esc, ".")
}

// Write 把 kvs 写进 path：一次全写完，中途失败时文件回到原样（edit.Atomically）。owned 的文件新建时是 0600。
func Write(path, format string, owned bool, kvs []KV) error {
	if err := Valid(path, format); err != nil {
		return err
	}
	if owned {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			f.Close()
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return edit.Atomically(func() error {
		for _, kv := range kvs {
			if err := writeOne(path, format, kv); err != nil {
				return err
			}
			if kv.Value == nil && kv.Prune != "" {
				if err := prune(path, format, kv.Key, kv.Prune); err != nil {
					return err
				}
			}
		}
		return nil
	}, path)
}

// prune 删掉 key 上面变成空对象的各级，最多到 upto。
func prune(path, format, key, upto string) error {
	parts := splitKey(key)
	limit := len(splitKey(upto))
	for i := len(parts) - 1; i >= limit && i >= 1; i-- {
		sub := joinKey(parts[:i])
		raw, ok, err := Read(path, format, sub)
		if err != nil || !ok {
			return err
		}
		if Canonical(raw) != "{}" {
			return nil
		}
		if err := writeOne(path, format, KV{Key: sub}); err != nil {
			return err
		}
	}
	return nil
}

func writeOne(path, format string, kv KV) error {
	del := kv.Value == nil
	switch format {
	case "json", "jsonc":
		if del {
			return edit.DelJSON(path, kv.Key)
		}
		return edit.SetJSON(path, edit.KV{Path: kv.Key, Value: kv.Value})
	case "yaml":
		if del {
			return edit.DelYAML(path, kv.Key)
		}
		return edit.SetYAML(path, edit.KV{Path: kv.Key, Value: kv.Value})
	case "env":
		if del {
			return edit.DelEnvFile(path, kv.Key)
		}
		var s string
		if json.Unmarshal(kv.Value, &s) != nil {
			s = string(kv.Value)
		}
		return edit.SetEnvFile(path, edit.KV{Path: kv.Key, Value: s})
	case "toml":
		parts := splitKey(kv.Key)
		key := parts[len(parts)-1]
		table := strings.Join(parts[:len(parts)-1], ".")
		if del {
			if table == "" {
				return edit.DelTOMLTop(path, key)
			}
			return edit.DelTOMLKey(path, table, key)
		}
		v, err := tomlValue(kv.Value)
		if err != nil {
			return fmt.Errorf("%s: %s: %w", path, kv.Key, err)
		}
		if table == "" {
			return edit.SetTOMLTop(path, edit.KV{Path: key, Value: v})
		}
		return edit.SetTOMLKey(path, table, key, v)
	}
	return fmt.Errorf("unknown format %q", format)
}

// tomlValue 把 JSON 值变成 pkg/edit 写 TOML 用的值：字符串和布尔交给它，其余拼成 TOML 字面量。
func tomlValue(raw json.RawMessage) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case bool:
		return x, nil
	case nil:
		return nil, errors.New("TOML has no null")
	}
	lit, err := tomlLiteral(v)
	if err != nil {
		return nil, err
	}
	return edit.Raw(lit), nil
}

// tomlLiteral 把一个 JSON 值写成 TOML 的字面量：数组、内联表。JSON 的字符串转义正好都是 TOML basic
// string 认的（\" \\ \b \f \n \r \t \uXXXX），所以字符串直接用 JSON 的写法。
func tomlLiteral(v any) (string, error) {
	switch x := v.(type) {
	case nil:
		return "", errors.New("TOML has no null")
	case string:
		b, err := marshal(x)
		return string(b), err
	case bool:
		if x {
			return "true", nil
		}
		return "false", nil
	case json.Number:
		return x.String(), nil
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			s, err := tomlLiteral(e)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			kb, _ := marshal(k)
			s, err := tomlLiteral(x[k])
			if err != nil {
				return "", err
			}
			parts[i] = string(kb) + " = " + s
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	}
	return "", fmt.Errorf("unsupported value %T", v)
}
