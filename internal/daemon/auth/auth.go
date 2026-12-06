package auth

import (
	"errors"
	"path/filepath"

	"github.com/jorben/birdie/internal/daemon/config"
)

// 数据目录里的文件名。
const (
	AdminHeadersFile = "admin-headers"
	KeysFile         = "keys.json"
)

// ErrSelfRemoval：不能删除当前请求自己用的那一组，避免把自己锁在外面。
var ErrSelfRemoval = errors.New("can't remove the admin header group this request is using")

// Auth 把两套凭证放在一起，管理 API 和控制 socket 调用同一组方法，写入路径只有一条。
type Auth struct {
	Headers *AdminHeaders
	Keys    *Keys
}

// Load 从数据目录 dir 读两套凭证；env 是 --admin-header 给的那一组。
func Load(dir string, env *config.Header) (*Auth, error) {
	h, err := LoadAdminHeaders(filepath.Join(dir, AdminHeadersFile), env)
	if err != nil {
		return nil, err
	}
	k, err := LoadKeys(filepath.Join(dir, KeysFile))
	if err != nil {
		return nil, err
	}
	return &Auth{Headers: h, Keys: k}, nil
}

// RemoveHeader 删除组 name。revokeKeys 时先吊销这一组签发的所有 key，再删组；中途失败时
// 重新执行即可，已吊销的不会重复处理。self 是发起请求的组 id（经控制 socket 时为空）。
func (a *Auth) RemoveHeader(name string, revokeKeys bool, self string) (Group, []Key, error) {
	g, ok := a.Headers.Lookup(name)
	if !ok {
		return Group{}, nil, ErrNotFound
	}
	if g.Env {
		return Group{}, nil, ErrEnvGroup
	}
	if self != "" && g.ID == self {
		return Group{}, nil, ErrSelfRemoval
	}
	revoked := []Key{}
	if revokeKeys {
		var err error
		if revoked, err = a.Keys.RevokeOwner(g.ID); err != nil {
			return Group{}, nil, err
		}
	}
	g, err := a.Headers.remove(name)
	if err != nil {
		return Group{}, revoked, err
	}
	return g, revoked, nil
}

// OwnerName 是 key 的签发组现在的组名；组已删除时 ok 为 false。
func (a *Auth) OwnerName(owner string) (name string, ok bool) {
	g, ok := a.Headers.ByID(owner)
	return g.Name, ok
}
