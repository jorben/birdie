// Package atomicfile 是 birdie 写状态文件的唯一入口（docs/m1/01-plan.md §4.3）。
//
// 写：临时文件 → fsync → rename（steady.WriteFile，Windows 上等过 rename 竞态），
// 同时维护 <file>.bak。读：文件不存在才是 fs.ErrNotExist；存在但无效时回退到 .bak，
// 都不行就返回 lastgood.ErrUnreadable，绝不当作空。
//
// .bak 有两种维护方式：
//
//   - Generational：.bak 是上一代（写之前把当前文件留作 .bak）。普通状态文件用它。
//   - Mirror：.bak 和当前文件始终是同一代，而且先写 .bak 再写文件，所以 .bak 永远不比文件旧。
//     keys.json、admin-headers 用它：回退到上一代会让刚吊销的凭证重新生效。
package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jorben/birdie/internal/x/lastgood"
	"github.com/jorben/birdie/internal/x/steady"
)

// Mode 决定 .bak 里放哪一代。
type Mode int

const (
	// Generational：.bak 是上一代。
	Generational Mode = iota
	// Mirror：.bak 和文件是同一代，先于文件写入。
	Mirror
)

// Valid 判断一份内容是不是完整有效的。
type Valid = lastgood.Valid

// ErrUnreadable：文件存在，但它和 .bak 都无效。
var ErrUnreadable = lastgood.ErrUnreadable

// Write 用 b 替换 path，权限 perm。valid 用来判断旧文件是否值得留作 .bak（Generational）；
// 写入的 b 本身必须有效，否则直接报错，避免把坏内容写进去。
func Write(path string, b []byte, perm fs.FileMode, valid Valid, mode Mode) error {
	if !valid(b) {
		return errors.New("atomicfile: refusing to write invalid contents to " + filepath.Base(path))
	}
	switch mode {
	case Mirror:
		if err := steady.WriteFile(lastgood.Bak(path), b, perm); err != nil {
			return err
		}
		return steady.WriteFile(path, b, perm)
	default:
		if err := lastgood.Keep(path, valid, perm); err != nil {
			return err
		}
		return steady.WriteFile(path, b, perm)
	}
}

// Read 读 path：有效就返回；存在但无效时返回 .bak 的内容（并记日志）；
// 不存在返回 fs.ErrNotExist；都不行返回包装了 ErrUnreadable 的错误。
func Read(path string, valid Valid) ([]byte, error) {
	return lastgood.Read(path, valid)
}

// Exists 报告 path 是否存在（读失败以外的错误按存在处理，交给 Read 报告）。
func Exists(path string) bool {
	_, err := steady.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// Remove 删除 path 和它的 .bak。
func Remove(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if berr := os.Remove(lastgood.Bak(path)); berr != nil && !errors.Is(berr, fs.ErrNotExist) && err == nil {
		err = berr
	}
	return err
}
