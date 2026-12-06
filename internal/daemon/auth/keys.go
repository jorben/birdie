package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
)

// KeyPrefix 是推理面 API Key 的前缀；完整的 key 是它加 43 个 base64url 字符。
const KeyPrefix = "bk-"

// Key 是一个推理面 API Key（只存哈希）。
type Key struct {
	ID        string    `json:"id"`
	Owner     string    `json:"owner"`  // 签发它的那组管理 header 的组 id
	Name      string    `json:"name"`   // 通常是 Agent 名，如 claude-code
	Prefix    string    `json:"prefix"` // 明文前 8 位，用于界面和日志
	Hash      string    `json:"hash"`   // sha256:<hex>
	Models    []string  `json:"models,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Allows 报告 key 能否使用模型 model（规范名）；Models 为空表示全部。
func (k Key) Allows(model string) bool {
	return len(k.Models) == 0 || slices.Contains(k.Models, model)
}

type keysFile struct {
	Version int   `json:"version"`
	Keys    []Key `json:"keys"`
}

// Keys 是 keys.json 里的全部 API Key。
type Keys struct {
	mu     sync.RWMutex
	path   string
	keys   []Key
	byHash map[string]int
	// used 是每个 key（按 id）最近一次通过认证的时间。只在内存里，重启后为空：写盘会让每个请求
	// 都写一次 keys.json（docs/m2/01-plan.md §5.8）。
	usedMu sync.Mutex
	used   map[string]time.Time
	now    func() time.Time
}

// LoadKeys 读 path（不存在时为空）。读不出时返回错误，Daemon 拒绝启动。
func LoadKeys(path string) (*Keys, error) {
	var f keysFile
	if _, err := store.ReadJSON(path, &f); err != nil {
		return nil, fmt.Errorf("api keys: %w", err)
	}
	k := &Keys{path: path}
	k.set(f.Keys)
	return k, nil
}

func (k *Keys) set(keys []Key) {
	k.keys = keys
	k.byHash = make(map[string]int, len(keys))
	for i, key := range keys {
		k.byHash[key.Hash] = i
	}
}

// save 写文件（Mirror：.bak 和文件同一代，回退不会让吊销的 key 复活）；成功后才替换内存状态。
func (k *Keys) save(keys []Key) error {
	if keys == nil {
		keys = []Key{}
	}
	if err := store.WriteJSON(k.path, keysFile{Version: store.FormatVersion, Keys: keys}, 0o600, atomicfile.Mirror); err != nil {
		return err
	}
	k.set(keys)
	return nil
}

// List 返回全部 key。
func (k *Keys) List() []Key {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return slices.Clone(k.keys)
}

// Get 按 id 查。
func (k *Keys) Get(id string) (Key, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	for _, key := range k.keys {
		if key.ID == id {
			return key, true
		}
	}
	return Key{}, false
}

// Issue 为 owner 签发一个名为 name 的 key，返回明文（只这一次）。只签发，不动已有的同名 key：
// Agent 可能正拿着旧 key，要等新配置写成功后再用 RevokeByName 清理（architecture.md §3.1）。
func (k *Keys) Issue(owner, name string, models []string) (Key, string, error) {
	name = strings.TrimSpace(name)
	if owner == "" {
		return Key{}, "", errors.New("auth: a key needs an owner")
	}
	if err := ValidName(name); err != nil {
		return Key{}, "", err
	}
	models, err := cleanModels(models)
	if err != nil {
		return Key{}, "", err
	}
	plain := KeyPrefix + newSecret()
	key := Key{ID: "key_" + store.RandomID(16), Owner: owner, Name: name, Prefix: plain[:8], Hash: hashKey(plain), Models: models, CreatedAt: now()}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.save(append(slices.Clone(k.keys), key)); err != nil {
		return Key{}, "", err
	}
	return key, plain, nil
}

// Revoke 吊销 id 那个 key。
func (k *Keys) Revoke(id string) (Key, error) {
	revoked, err := k.revokeWhere(func(key Key) bool { return key.ID == id })
	if err != nil {
		return Key{}, err
	}
	if len(revoked) == 0 {
		return Key{}, fmt.Errorf("key %q %w", id, ErrNotFound)
	}
	return revoked[0], nil
}

// RevokeByName 吊销 owner 名下、名字是 name、id 不是 keep 的所有 key。幂等：没有可吊销的时
// 返回空列表。只在同一个 owner 内进行，两台设备不会互相吊销。
func (k *Keys) RevokeByName(owner, name, keep string) ([]Key, error) {
	name = strings.TrimSpace(name)
	return k.revokeWhere(func(key Key) bool { return key.Owner == owner && key.Name == name && key.ID != keep })
}

// RevokeOwner 吊销 owner 签发的所有 key（删除管理 header 时连带吊销）。
func (k *Keys) RevokeOwner(owner string) ([]Key, error) {
	return k.revokeWhere(func(key Key) bool { return key.Owner == owner })
}

func (k *Keys) revokeWhere(match func(Key) bool) ([]Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var keep, revoked []Key
	for _, key := range k.keys {
		if match(key) {
			revoked = append(revoked, key)
		} else {
			keep = append(keep, key)
		}
	}
	if len(revoked) == 0 {
		return []Key{}, nil
	}
	if err := k.save(keep); err != nil {
		return nil, err
	}
	return revoked, nil
}

// Verify 按明文查 key；查到时记下这个 key 最近一次使用的时间（LastUsed）。
func (k *Keys) Verify(plain string) (Key, bool) {
	if !strings.HasPrefix(plain, KeyPrefix) || len(plain) != len(KeyPrefix)+43 {
		return Key{}, false
	}
	h := hashKey(plain)
	k.mu.RLock()
	i, ok := k.byHash[h]
	var key Key
	if ok {
		key = k.keys[i]
	}
	k.mu.RUnlock()
	if !ok {
		return Key{}, false
	}
	now := time.Now
	if k.now != nil {
		now = k.now
	}
	k.usedMu.Lock()
	if k.used == nil {
		k.used = map[string]time.Time{}
	}
	k.used[key.ID] = now().UTC()
	k.usedMu.Unlock()
	return key, true
}

// LastUsed 是 id 最近一次通过认证的时间；这次启动以来没用过时为零值。
func (k *Keys) LastUsed(id string) time.Time {
	k.usedMu.Lock()
	defer k.usedMu.Unlock()
	return k.used[id]
}

func hashKey(plain string) string {
	d := sha256.Sum256([]byte(plain))
	return "sha256:" + hex.EncodeToString(d[:])
}

func cleanModels(models []string) ([]string, error) {
	var out []string
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" || len(m) > 256 {
			return nil, fmt.Errorf("%w: empty or overlong model %q", ErrInvalidModels, m)
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out, nil
}

// KeyFromRequest 按各协议客户端的习惯取 API Key（docs/m1/01-plan.md §5.2）：
// Authorization: Bearer、x-api-key、x-goog-api-key、查询参数 key。
func KeyFromRequest(r *http.Request) string {
	if v := r.Header.Get("Authorization"); v != "" {
		if scheme, tok, ok := strings.Cut(v, " "); ok && strings.EqualFold(scheme, "Bearer") {
			return strings.TrimSpace(tok)
		}
	}
	for _, h := range []string{"x-api-key", "x-goog-api-key"} {
		if v := strings.TrimSpace(r.Header.Get(h)); v != "" {
			return v
		}
	}
	return r.URL.Query().Get("key")
}
