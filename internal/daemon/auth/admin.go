// Package auth 是 birdied 的两套凭证（docs/m1/01-plan.md §5，architecture.md §4.3）：
// 管理面的管理 header（多组，每台设备一组）和推理面的 API Key。两者都只存 SHA-256 哈希，
// 明文只在生成时返回一次。文件读不出时加载失败，Daemon 拒绝启动，绝不当作“没有凭证”。
package auth

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
)

// EnvGroup 是 --admin-header / BIRDIE_ADMIN_HEADER 那一组的组名和组 id。
const EnvGroup = "env"

// 错误。调用方（管理 API、控制 socket）按它们映射成错误码。
var (
	ErrNotFound      = errors.New("not found")
	ErrExists        = errors.New("already exists")
	ErrEnvGroup      = errors.New("the env group comes from --admin-header / BIRDIE_ADMIN_HEADER and can't be changed here")
	ErrInvalidName   = errors.New("invalid name")
	ErrInvalidHeader = errors.New("invalid header name")
	ErrInvalidModels = errors.New("invalid model list")
)

// Group 是一组管理 header（通常一台设备一组）。
type Group struct {
	ID        string    // 随机生成，rotate 时不变，删掉后不再分配；API Key 的 owner 记它
	Name      string    // 设备名，用于命令行和界面；实例内唯一（不区分大小写）
	Header    string    // header 名，如 X-Birdie-Admin-Key
	CreatedAt time.Time // 创建或最近一次 rotate 的时间
	Env       bool      // 来自 --admin-header / BIRDIE_ADMIN_HEADER，不落盘
	digest    [sha256.Size]byte
}

const (
	adminMagic   = "# birdie admin headers v1"
	adminColumns = "# id\tname\theader\tsha256\tcreatedAt"
)

// AdminHeaders 是 admin-headers 文件里的各组，加上环境变量给的那一组。
type AdminHeaders struct {
	mu     sync.RWMutex
	path   string
	groups []Group
	env    *Group
}

// LoadAdminHeaders 读 path（不存在时为空）；env 是 --admin-header 给的那一组，可以为 nil。
func LoadAdminHeaders(path string, env *config.Header) (*AdminHeaders, error) {
	a := &AdminHeaders{path: path}
	b, err := atomicfile.Read(path, validAdminFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("admin headers: %w", err)
	default:
		if a.groups, err = parseAdmin(b); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if env != nil {
		a.env = &Group{ID: EnvGroup, Name: EnvGroup, Header: env.Name, Env: true, digest: sha256.Sum256([]byte(env.Value))}
	}
	return a, nil
}

func validAdminFile(b []byte) bool {
	_, err := parseAdmin(b)
	return err == nil
}

func parseAdmin(b []byte) ([]Group, error) {
	if !bytes.HasPrefix(b, []byte(adminMagic+"\n")) {
		return nil, errors.New("not a birdie admin-headers file")
	}
	var out []Group
	sc := bufio.NewScanner(bytes.NewReader(b))
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			return nil, fmt.Errorf("line %d: want 5 tab-separated fields, got %d", n, len(f))
		}
		g := Group{ID: f[0], Name: f[1], Header: f[2]}
		hexDigest, ok := strings.CutPrefix(f[3], "sha256:")
		raw, err := hex.DecodeString(hexDigest)
		if !ok || err != nil || len(raw) != sha256.Size {
			return nil, fmt.Errorf("line %d: bad hash", n)
		}
		copy(g.digest[:], raw)
		if g.CreatedAt, err = time.Parse(time.RFC3339, f[4]); err != nil {
			return nil, fmt.Errorf("line %d: bad time: %w", n, err)
		}
		if g.ID == "" || ValidName(g.Name) != nil || !config.ValidHeaderName(g.Header) {
			return nil, fmt.Errorf("line %d: bad group", n)
		}
		out = append(out, g)
	}
	return out, sc.Err()
}

func formatAdmin(groups []Group) []byte {
	var b bytes.Buffer
	b.WriteString(adminMagic + "\n# Written by birdied; do not edit while it runs. Values are SHA-256 hashes.\n" + adminColumns + "\n")
	for _, g := range groups {
		fmt.Fprintf(&b, "%s\t%s\t%s\tsha256:%x\t%s\n", g.ID, g.Name, g.Header, g.digest, g.CreatedAt.UTC().Format(time.RFC3339))
	}
	return b.Bytes()
}

// save 写文件；失败时调用方恢复内存里的状态。
func (a *AdminHeaders) save(groups []Group) error {
	if err := atomicfile.Write(a.path, formatAdmin(groups), 0o600, validAdminFile, atomicfile.Mirror); err != nil {
		return err
	}
	a.groups = groups
	return nil
}

// List 返回所有组，环境变量那一组在最前面。
func (a *AdminHeaders) List() []Group {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]Group, 0, len(a.groups)+1)
	if a.env != nil {
		out = append(out, *a.env)
	}
	return append(out, a.groups...)
}

// Len 是组数（含环境变量那一组）。
func (a *AdminHeaders) Len() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	n := len(a.groups)
	if a.env != nil {
		n++
	}
	return n
}

// ByID 按组 id 查。
func (a *AdminHeaders) ByID(id string) (Group, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.env != nil && a.env.ID == id {
		return *a.env, true
	}
	for _, g := range a.groups {
		if g.ID == id {
			return g, true
		}
	}
	return Group{}, false
}

func (a *AdminHeaders) index(name string) int {
	return slices.IndexFunc(a.groups, func(g Group) bool { return strings.EqualFold(g.Name, name) })
}

// Add 新增一组，返回明文值（只这一次）。header 为空时用默认名。
func (a *AdminHeaders) Add(name, header string) (Group, string, error) {
	name = strings.TrimSpace(name)
	if err := ValidName(name); err != nil {
		return Group{}, "", err
	}
	if strings.EqualFold(name, EnvGroup) {
		return Group{}, "", fmt.Errorf("%w: %q is reserved", ErrInvalidName, EnvGroup)
	}
	if header == "" {
		header = config.DefaultAdminHeader
	}
	if !config.ValidHeaderName(header) {
		return Group{}, "", fmt.Errorf("%w: %q", ErrInvalidHeader, header)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.index(name) >= 0 {
		return Group{}, "", fmt.Errorf("admin header group %q %w", name, ErrExists)
	}
	value := newSecret()
	g := Group{ID: a.newID(), Name: name, Header: header, CreatedAt: now(), digest: sha256.Sum256([]byte(value))}
	if err := a.save(append(slices.Clone(a.groups), g)); err != nil {
		return Group{}, "", err
	}
	return g, value, nil
}

// newID 生成一个不和现有组重复的组 id。60 bit 随机数，被删掉的 id 实际上不会再出现。
func (a *AdminHeaders) newID() string {
	for {
		id := "ah_" + store.RandomID(12)
		if !slices.ContainsFunc(a.groups, func(g Group) bool { return g.ID == id }) {
			return id
		}
	}
}

// Rotate 换掉 name 那一组的值，旧值立即失效；组 id 不变。
func (a *AdminHeaders) Rotate(name string) (Group, string, error) {
	if strings.EqualFold(strings.TrimSpace(name), EnvGroup) {
		return Group{}, "", ErrEnvGroup
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := a.index(strings.TrimSpace(name))
	if i < 0 {
		return Group{}, "", fmt.Errorf("admin header group %q %w", name, ErrNotFound)
	}
	value := newSecret()
	groups := slices.Clone(a.groups)
	groups[i].digest = sha256.Sum256([]byte(value))
	groups[i].CreatedAt = now()
	if err := a.save(groups); err != nil {
		return Group{}, "", err
	}
	return groups[i], value, nil
}

// Lookup 按组名查（不区分大小写）。
func (a *AdminHeaders) Lookup(name string) (Group, bool) {
	name = strings.TrimSpace(name)
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.env != nil && strings.EqualFold(name, EnvGroup) {
		return *a.env, true
	}
	if i := a.index(name); i >= 0 {
		return a.groups[i], true
	}
	return Group{}, false
}

// remove 删掉 name 那一组。
func (a *AdminHeaders) remove(name string) (Group, error) {
	if strings.EqualFold(strings.TrimSpace(name), EnvGroup) {
		return Group{}, ErrEnvGroup
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := a.index(strings.TrimSpace(name))
	if i < 0 {
		return Group{}, fmt.Errorf("admin header group %q %w", name, ErrNotFound)
	}
	g := a.groups[i]
	if err := a.save(slices.Delete(slices.Clone(a.groups), i, i+1)); err != nil {
		return Group{}, err
	}
	return g, nil
}

// Verify 检查请求是否带着任意一组的 header。header 名不区分大小写，值的哈希做常量时间比较。
func (a *AdminHeaders) Verify(h http.Header) (Group, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var found *Group
	check := func(g *Group) {
		for _, v := range h.Values(g.Header) {
			d := sha256.Sum256([]byte(strings.TrimSpace(v)))
			if subtle.ConstantTimeCompare(d[:], g.digest[:]) == 1 && found == nil {
				found = g
			}
		}
	}
	if a.env != nil {
		check(a.env)
	}
	for i := range a.groups {
		check(&a.groups[i])
	}
	if found == nil {
		return Group{}, false
	}
	return *found, true
}

// ValidName 检查组名或 key 名：1–64 个字符，可以是中文和空格，不能有控制字符和 “/”
// （界面上 key 显示为 “组名/key 名”）。
func ValidName(name string) error {
	n := utf8.RuneCountInString(name)
	if n == 0 || n > 64 || !utf8.ValidString(name) || strings.TrimSpace(name) != name {
		return fmt.Errorf("%w %q: want 1–64 characters without leading or trailing spaces", ErrInvalidName, name)
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == '/' {
			return fmt.Errorf("%w %q: no control characters or '/'", ErrInvalidName, name)
		}
	}
	return nil
}

// newSecret 是 32 字节随机数的 base64url（43 个字符）。熵足够，所以直接用 SHA-256 存储。
func newSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// now 是 time.Now，精确到秒；测试里替换。
var now = func() time.Time { return time.Now().UTC().Truncate(time.Second) }
