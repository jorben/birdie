// Package instances 管理桌面端连接的实例（docs/m2/01-plan.md §4.3、§4.4）：instances.json、
// 管理 header 存钥匙串、每个实例一个 pkg/client 加一条 SSE、兼容性、401 的处理。
//
// M2 只有本地实例，但数据结构支持多个；远端实例的添加和管理在 M3。
package instances

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/jorben/birdie/internal/x/atomicfile"
)

// 实例的类型。
const (
	KindLocal  = "local"
	KindRemote = "remote"
)

// Instance 是 instances.json 里的一个实例。管理 header 的值不在这里，在钥匙串（Secrets）里。
type Instance struct {
	ID   string `json:"id"` // 桌面端本地生成，和 Daemon 的 instanceId 无关
	Name string `json:"name"`
	Kind string `json:"kind"`
	// AdminURL 是管理地址；本地实例每次从 runtime.json 重新读（换过端口），这里是最后一次的值。
	AdminURL string `json:"adminURL"`
	// Header 是管理 header 的名字；Device 是它所在的组名（本地实例默认是主机名）。
	Header string `json:"header"`
	Device string `json:"device"`
	// DaemonID 是最近一次连上时 Daemon 报告的 instanceId，用来发现“同一个地址换了一个 Daemon”。
	DaemonID string `json:"daemonId,omitempty"`
	// DataDir、Service 只对本地实例有意义：Daemon 的数据目录和用户级服务名（W4）。
	DataDir string `json:"dataDir,omitempty"`
	Service string `json:"service,omitempty"`
}

type file struct {
	Version   int        `json:"version"`
	Instances []Instance `json:"instances"`
}

const fileVersion = 1

// Store 是 instances.json。不并发安全：桌面端只在主线程上改它。
type Store struct {
	path string
	list []Instance
}

func valid(b []byte) bool {
	var f file
	return json.Unmarshal(b, &f) == nil && f.Version >= 1
}

// Open 读 path。不存在时是空的；读不出来（连 .bak 也坏了）时返回错误，不当作“没有实例”：
// 那样下一次写入会把用户的实例列表清掉（docs/m1/03-lessons.md §1）。
func Open(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := atomicfile.Read(path, valid)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("instances: %w", err)
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("instances: %w", err)
	}
	if f.Version > fileVersion {
		return nil, fmt.Errorf("instances: %s has format version %d, newer than this app understands (%d)", filepath.Base(path), f.Version, fileVersion)
	}
	s.list = f.Instances
	return s, nil
}

// List 返回全部实例。
func (s *Store) List() []Instance { return slices.Clone(s.list) }

// Get 按 id 查。
func (s *Store) Get(id string) (Instance, bool) {
	for _, in := range s.list {
		if in.ID == id {
			return in, true
		}
	}
	return Instance{}, false
}

// Local 返回本地实例（M2 最多一个）。
func (s *Store) Local() (Instance, bool) {
	for _, in := range s.list {
		if in.Kind == KindLocal {
			return in, true
		}
	}
	return Instance{}, false
}

// Put 新增或替换（按 id）一个实例并写盘；id 为空时生成一个。返回写进去的实例。
func (s *Store) Put(in Instance) (Instance, error) {
	if in.ID == "" {
		in.ID = newID()
	}
	if in.Kind != KindLocal && in.Kind != KindRemote {
		return Instance{}, fmt.Errorf("instances: unknown kind %q", in.Kind)
	}
	list := slices.Clone(s.list)
	if i := slices.IndexFunc(list, func(x Instance) bool { return x.ID == in.ID }); i >= 0 {
		list[i] = in
	} else {
		if in.Kind == KindLocal && slices.ContainsFunc(list, func(x Instance) bool { return x.Kind == KindLocal }) {
			return Instance{}, errors.New("instances: there is a local instance already")
		}
		list = append(list, in)
	}
	if err := s.save(list); err != nil {
		return Instance{}, err
	}
	return in, nil
}

// Remove 删除一个实例并写盘；不存在时什么都不做。
func (s *Store) Remove(id string) error {
	list := slices.DeleteFunc(slices.Clone(s.list), func(x Instance) bool { return x.ID == id })
	if len(list) == len(s.list) {
		return nil
	}
	return s.save(list)
}

func (s *Store) save(list []Instance) error {
	if list == nil {
		list = []Instance{}
	}
	b, err := json.MarshalIndent(file{Version: fileVersion, Instances: list}, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, append(b, '\n'), 0o600, valid, atomicfile.Generational); err != nil {
		return err
	}
	s.list = list
	return nil
}

func newID() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "in_" + string(b)
}
