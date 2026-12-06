package agentdecl

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/agentdecl"
)

// Agent 是一份加载好的声明。
type Agent struct {
	Decl *agentdecl.Decl
	// Builtin：编在桌面端里的声明，不需要确认
	Builtin bool
	// Source 是用户目录里声明文件的路径（内置的为空）
	Source string
	// Hash 是声明内容的 SHA-256：内容变了要重新确认（§7.2）
	Hash string
	// Confirmed：内置的，或者所有者确认过这个 Hash
	Confirmed bool
}

// ID 是 Agent 的 id。
func (a *Agent) ID() string { return a.Decl.ID }

// KeyName 是接入时签发的 API Key 的名字（§7.2、§7.3）：内置的是 id，非内置的是 ext-<id>（清理旧 key
// 按名字做，重名会吊销别的 Agent 的 key）；dev 构建再加 -dev（D33）。
func (a *Agent) KeyName(suffix string) string {
	if a.Builtin {
		return a.Decl.ID + suffix
	}
	return "ext-" + a.Decl.ID + suffix
}

// Files 是每个文件解析好、检查过的路径（Alt 里已经存在的那个优先）。每次读写之前都要重新调用：
// 环境变量和符号链接会变（§7.2）。
func (a *Agent) Files(env Env) ([]string, error) {
	out := make([]string, len(a.Decl.Files))
	for i, f := range a.Decl.Files {
		p, err := env.Resolve(f, a.Builtin)
		if err != nil {
			return nil, err
		}
		for _, alt := range f.Alt {
			if strings.ContainsAny(alt, `/\`) || alt == ".." {
				return nil, &PathError{Path: alt, Why: "alt is a file name, not a path"}
			}
			cand := filepath.Join(filepath.Dir(p), alt)
			if _, err := os.Stat(p); err == nil {
				break
			}
			if _, err := os.Stat(cand); err == nil {
				if err := env.Check(cand, false); err != nil && !a.Builtin {
					return nil, err
				}
				p = cand
				break
			}
		}
		out[i] = p
	}
	return out, nil
}

// LoadError 是一份声明没有加载的原因（界面在 Agent 页列出来）。
type LoadError struct {
	Source string
	Err    error
}

func (e LoadError) Error() string { return e.Source + ": " + e.Err.Error() }

// Confirmations 是 agents/confirmed.json：所有者确认过的非内置声明，id → 内容哈希。
type Confirmations struct {
	path string
	m    map[string]string
}

type confirmFile struct {
	Version   int               `json:"version"`
	Confirmed map[string]string `json:"confirmed"`
}

func validConfirm(b []byte) bool {
	var f confirmFile
	return json.Unmarshal(b, &f) == nil && f.Version >= 1
}

// OpenConfirmations 读 path；不存在时是空的，读不出来时报错（不能当作“都没确认”悄悄覆盖掉）。
func OpenConfirmations(path string) (*Confirmations, error) {
	c := &Confirmations{path: path, m: map[string]string{}}
	b, err := atomicfile.Read(path, validConfirm)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var f confirmFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	if f.Confirmed != nil {
		c.m = f.Confirmed
	}
	return c, nil
}

// Confirmed 报告 id 的 hash 有没有确认过。
func (c *Confirmations) Confirmed(id, hash string) bool { return c.m[id] == hash }

// Confirm 记下所有者确认了 id 的这个 hash。
func (c *Confirmations) Confirm(id, hash string) error {
	m := map[string]string{}
	for k, v := range c.m {
		m[k] = v
	}
	m[id] = hash
	return c.save(m)
}

// Forget 去掉 id 的确认（声明被删了）。
func (c *Confirmations) Forget(id string) error {
	if _, ok := c.m[id]; !ok {
		return nil
	}
	m := map[string]string{}
	for k, v := range c.m {
		if k != id {
			m[k] = v
		}
	}
	return c.save(m)
}

func (c *Confirmations) save(m map[string]string) error {
	b, err := json.MarshalIndent(confirmFile{Version: 1, Confirmed: m}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	if err := atomicfile.Write(c.path, append(b, '\n'), 0o600, validConfirm, atomicfile.Mirror); err != nil {
		return err
	}
	c.m = m
	return nil
}

// Hash 是声明内容的哈希。
func Hash(b []byte) string {
	s := sha256.Sum256(b)
	return fmt.Sprintf("%x", s)
}

// Load 加载内置声明和用户目录 dir 里的 *.agent.json（§7.2）。规则：
//   - 内置的总是加载，不需要确认；它们之间冲突是 bug，返回错误。
//   - 用户目录的按文件名顺序加载；看不懂的（解析、校验失败）、id 和已经加载的重复的、要写的文件和键和
//     已经加载的声明冲突的、路径不允许的，都拒绝，原因放进 []LoadError，别的照常加载。
//   - 非内置的声明，Confirmed 由 confirms 决定；没确认的调用方不列出来、不读写它的文件。
func Load(env Env, builtin [][]byte, dir string, confirms *Confirmations) ([]*Agent, []LoadError, error) {
	var agents []*Agent
	type slot struct{ path, key string }
	owner := map[slot]string{}
	claim := func(a *Agent) error {
		files, err := a.Files(env)
		if err != nil {
			return err
		}
		var mine []slot
		for i, f := range a.Decl.Files {
			p := strings.ToLower(realpath(files[i]))
			for _, fl := range f.Fields {
				s := slot{p, fl.Key}
				if other, ok := owner[s]; ok {
					return fmt.Errorf("%s in %s is written by %s already", fl.Key, files[i], other)
				}
				mine = append(mine, s)
			}
			if f.Owned {
				s := slot{p, ""}
				if other, ok := owner[s]; ok {
					return fmt.Errorf("%s is owned by %s already", files[i], other)
				}
				mine = append(mine, s)
			}
		}
		for _, s := range mine {
			owner[s] = a.Decl.ID
		}
		return nil
	}
	ids := map[string]bool{}
	for _, b := range builtin {
		d, err := agentdecl.Parse(b)
		if err != nil {
			return nil, nil, fmt.Errorf("built-in agent declaration: %w", err)
		}
		if ids[d.ID] {
			return nil, nil, fmt.Errorf("built-in agent declaration %q twice", d.ID)
		}
		a := &Agent{Decl: d, Builtin: true, Hash: Hash(b), Confirmed: true}
		// 内置声明的路径检查不通过（比如环境变量指向了禁区）时，这个 Agent 用不了，但不是 bug
		if err := claim(a); err != nil && !errors.Is(err, ErrNotAllowed) {
			return nil, nil, fmt.Errorf("built-in agent declaration %q: %w", d.ID, err)
		}
		ids[d.ID] = true
		agents = append(agents, a)
	}
	var problems []LoadError
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return agents, nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".agent.json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		src := filepath.Join(dir, name)
		b, err := os.ReadFile(src)
		if err != nil {
			problems = append(problems, LoadError{src, err})
			continue
		}
		d, err := agentdecl.Parse(b)
		if err != nil {
			problems = append(problems, LoadError{src, err})
			continue
		}
		if ids[d.ID] {
			problems = append(problems, LoadError{src, fmt.Errorf("id %q is taken by another agent declaration", d.ID)})
			continue
		}
		a := &Agent{Decl: d, Source: src, Hash: Hash(b)}
		a.Confirmed = confirms != nil && confirms.Confirmed(d.ID, a.Hash)
		if err := claim(a); err != nil {
			problems = append(problems, LoadError{src, err})
			continue
		}
		ids[d.ID] = true
		agents = append(agents, a)
	}
	return agents, problems, nil
}
