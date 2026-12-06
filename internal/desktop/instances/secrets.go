package instances

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jorben/birdie/internal/x/atomicfile"
)

// ErrNoSecret：没有存这个条目。
var ErrNoSecret = errors.New("no such secret")

// Secrets 存管理 header 的值。条目名是 <实例 id>/admin-header（§4.3）。
type Secrets interface {
	Get(key string) ([]byte, error) // 没有时返回 ErrNoSecret
	Set(key string, value []byte) error
	Delete(key string) error // 没有时不算错
}

// SecretKey 是实例 id 的管理 header 在 Secrets 里的条目名。
func SecretKey(instanceID string) string { return instanceID + "/admin-header" }

// FileSecrets 是钥匙串不可用时的兜底：数据目录里一个 0600 的文件（§4.3、§11 第 8 条）。
// 只发生在没有 Secret Service 的 Linux 上，以及 macOS 上的 dev 构建（每次重新编译读钥匙串都要
// 系统询问一次）。本地实例的数据目录本来就对同一用户可读，文件兜底没有降低门槛。界面上要标明。
type FileSecrets struct {
	Path string
	mu   sync.Mutex
}

func validSecrets(b []byte) bool {
	// 一行一个 key=value，value 是十六进制；空文件也有效
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line != "" && !strings.Contains(line, "=") {
			return false
		}
	}
	return true
}

func (f *FileSecrets) read() (map[string]string, error) {
	m := map[string]string{}
	b, err := atomicfile.Read(f.Path, validSecrets)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[k] = v
		}
	}
	return m, nil
}

func (f *FileSecrets) write(m map[string]string) error {
	var sb strings.Builder
	for k, v := range m {
		fmt.Fprintf(&sb, "%s=%s\n", k, v)
	}
	if err := os.MkdirAll(filepath.Dir(f.Path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(f.Path, []byte(sb.String()), 0o600, validSecrets, atomicfile.Mirror)
}

func (f *FileSecrets) Get(key string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.read()
	if err != nil {
		return nil, err
	}
	v, ok := m[key]
	if !ok {
		return nil, ErrNoSecret
	}
	return decodeHex(v)
}

func (f *FileSecrets) Set(key string, value []byte) error {
	if strings.ContainsAny(key, "=\n") {
		return fmt.Errorf("secrets: bad key %q", key)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.read()
	if err != nil {
		return err
	}
	m[key] = fmt.Sprintf("%x", value)
	return f.write(m)
}

func (f *FileSecrets) Delete(key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.read()
	if err != nil {
		return err
	}
	if _, ok := m[key]; !ok {
		return nil
	}
	delete(m, key)
	return f.write(m)
}

func decodeHex(s string) ([]byte, error) {
	if len(s)%2 != 0 {
		return nil, errors.New("secrets: corrupt value")
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		var b byte
		if _, err := fmt.Sscanf(s[2*i:2*i+2], "%02x", &b); err != nil {
			return nil, errors.New("secrets: corrupt value")
		}
		out[i] = b
	}
	return out, nil
}
