package localhost

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/x/atomicfile"
)

// stash.json：每个 Agent 接入前的样子（§4.3、§7.1）。被覆盖的键里可能有用户自己的密钥（接入前的
// ANTHROPIC_AUTH_TOKEN），所以文件是 0600，内容不进日志、不进界面、不离开本机，用途只有还原。

// Original 是一个键接入前的值。
type Original struct {
	Present bool            `json:"present"`
	Value   json.RawMessage `json:"value,omitempty"`
	// Prune 是接入时这个键路径上第一个不存在的一级（agentdecl.MissingAncestor）：断开时删掉键之后，
	// 这一级以下变空的对象一起去掉
	Prune string `json:"prune,omitempty"`
}

// FileStash 是一个文件接入前的样子：整份文件的快照，加上 birdie 要改的每个键的原值。
type FileStash struct {
	Path    string `json:"path"`
	Format  string `json:"format"`
	Owned   bool   `json:"owned,omitempty"`
	Existed bool   `json:"existed"`
	// Snapshot 是接入前的字节（Existed 时）
	Snapshot []byte              `json:"snapshot,omitempty"`
	Keys     map[string]Original `json:"keys"`
}

// AgentStash 是一个 Agent 的 stash。
type AgentStash struct {
	Files []FileStash `json:"files"`
}

func (s *AgentStash) file(path string) *FileStash {
	for i := range s.Files {
		if s.Files[i].Path == path {
			return &s.Files[i]
		}
	}
	return nil
}

// applied.json：birdie 写进去的值，用来检测漂移（§7.1）。密钥字段只存哈希。

// FileApplied 是 birdie 最后一次写完一个文件之后的样子。
type FileApplied struct {
	Path string `json:"path"`
	// Written 是 birdie 最后一次写完时整个文件的 SHA-256（"absent" 表示文件不在）：断开时文件还是这个
	// 样子，就放回快照，逐字节还原（§7.1）
	Written string `json:"written"`
	// Fields 是键 → 写进去的值的规范形式；密钥是 "sha256:<hex>"
	Fields map[string]string `json:"fields"`
}

// Applied 是一个 Agent 接入的记录。
type Applied struct {
	At time.Time `json:"at"`
	// InstanceID 是桌面端的实例 id（instances.json），DaemonID 是那个 Daemon 的 instanceId
	InstanceID   string        `json:"instanceId"`
	DaemonID     string        `json:"daemonId"`
	InferenceURL string        `json:"inferenceURL"`
	KeyID        string        `json:"keyId"`
	KeyName      string        `json:"keyName"`
	Model        string        `json:"model"`
	Files        []FileApplied `json:"files"`
	// Launch 是 launch 方式接入的启动命令
	Launch []string `json:"launch,omitempty"`
}

func (a *Applied) file(path string) *FileApplied {
	for i := range a.Files {
		if a.Files[i].Path == path {
			return &a.Files[i]
		}
	}
	return nil
}

type stateFile struct {
	Version int                    `json:"version"`
	Stash   map[string]*AgentStash `json:"stash,omitempty"`
	Applied map[string]*Applied    `json:"applied,omitempty"`
}

func validState(b []byte) bool {
	var f stateFile
	return json.Unmarshal(b, &f) == nil && f.Version >= 1
}

// ErrStateUnreadable：stash.json 或 applied.json 读不出来（连 .bak 也坏了）。这时不允许接入和断开，
// 免得用错误的内容覆盖用户的配置（§4.3）。
var ErrStateUnreadable = errors.New("the agent state files cannot be read")

// state 读写 stash.json 和 applied.json。
type state struct {
	mu          sync.Mutex
	stashPath   string
	appliedPath string
}

func load[T any](path string) (map[string]T, error) {
	m := map[string]T{}
	b, err := atomicfile.Read(path, validState)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrStateUnreadable, filepath.Base(path), err)
	}
	var f struct {
		Version int          `json:"version"`
		Agents  map[string]T `json:"agents"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrStateUnreadable, filepath.Base(path), err)
	}
	if f.Version > 1 {
		return nil, fmt.Errorf("%w: %s has format version %d, newer than this app", ErrStateUnreadable, filepath.Base(path), f.Version)
	}
	if f.Agents != nil {
		m = f.Agents
	}
	return m, nil
}

func save[T any](path string, m map[string]T) error {
	b, err := json.MarshalIndent(struct {
		Version int          `json:"version"`
		Agents  map[string]T `json:"agents"`
	}{1, m}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Mirror：.bak 和文件同一代，回退不会让旧的 stash 复活
	return atomicfile.Write(path, append(b, '\n'), 0o600, validState, atomicfile.Mirror)
}

func (s *state) stashes() (map[string]*AgentStash, error) { return load[*AgentStash](s.stashPath) }
func (s *state) applieds() (map[string]*Applied, error)   { return load[*Applied](s.appliedPath) }
func (s *state) saveStash(m map[string]*AgentStash) error { return save(s.stashPath, m) }
func (s *state) saveApplied(m map[string]*Applied) error  { return save(s.appliedPath, m) }

// fileHash 是文件现在的 SHA-256；不在时是 "absent"。
func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "absent", nil
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

// recorded 是 applied 里记下的一个字段的值：密钥只记哈希；模型列表也只记哈希（Codex 的目录每个模型带
// 20 KB 的指令，原样记下来 applied.json 会很大），同步时比较它有没有变。
func recorded(f agentdecl.FieldWrite) string {
	switch f.Kind {
	case "secret":
		return secretHash(f.Value)
	case "modelList":
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(agentdecl.Canonical(f.Value))))
	}
	return agentdecl.Canonical(f.Value)
}

func secretHash(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		s = string(raw)
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))
}
