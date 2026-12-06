package instances

import (
	"errors"
	"runtime"

	"github.com/egoist/mygo"
)

// Keychain 是系统的钥匙串（MyGo 的 Secrets：macOS 的钥匙串、Linux 的 Secret Service、
// Windows 的凭据管理器）。service 显式指定为 bundle id，不随运行方式变（§4.3）。
type Keychain struct{ Service string }

func (k Keychain) store() mygo.SecretsModule { return mygo.Secrets.Service(k.Service) }

func (k Keychain) Get(key string) ([]byte, error) {
	v, err := k.store().Get(key)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, ErrNoSecret
	}
	return v, err
}

func (k Keychain) Set(key string, value []byte) error { return k.store().Set(key, value) }

func (k Keychain) Delete(key string) error { return k.store().Delete(key) }

// OpenSecrets 选存管理 header 的地方：能用钥匙串就用；Linux 上没有 Secret Service 时
// （errors.ErrUnsupported），以及 macOS 上的 dev 构建（每次重新编译读钥匙串都会被系统询问），
// 用数据目录里的文件 fallback。fellBack 为真时界面要标明“系统钥匙串不可用，管理 header 存在文件里”。
func OpenSecrets(service, fallback string, dev bool) (s Secrets, fellBack bool) {
	if dev && runtime.GOOS == "darwin" {
		return &FileSecrets{Path: fallback}, true
	}
	k := Keychain{Service: service}
	if _, err := k.Get("birdie-probe"); err != nil && !errors.Is(err, ErrNoSecret) {
		if errors.Is(err, errors.ErrUnsupported) {
			return &FileSecrets{Path: fallback}, true
		}
	}
	return k, false
}
