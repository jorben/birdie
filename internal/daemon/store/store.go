// Package store 管理 birdied 的数据目录（docs/m1/01-plan.md §4.2–§4.5）：
// daemon.lock、instance.json、secret.key、runtime.json，以及各状态文件共用的
// 带版本 JSON 读写。各业务包自己的文件（keys.json 等）由各包经 ReadJSON / WriteJSON 读写。
package store

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/internal/x/filelock"
	"github.com/jorben/birdie/internal/x/lastgood"
	"github.com/jorben/birdie/internal/x/steady"
)

// 数据目录里的文件名。
const (
	LockFile     = "daemon.lock"
	RuntimeFile  = "runtime.json"
	InstanceFile = "instance.json"
	SecretFile   = "secret.key"
	SocketFile   = "birdied.sock"
)

// FormatVersion 是 birdie 写出的 JSON 状态文件当前的格式版本（顶层 "version"）。
const FormatVersion = 1

// ErrLocked：同一个数据目录已经有一个 Daemon 在运行。
var ErrLocked = errors.New("another birdied is already running with this data directory")

// Dir 是一个已打开（已加锁）的数据目录。
type Dir struct {
	path string
	lock *os.File
}

// Open 创建（权限 0700）并锁住数据目录。锁用操作系统的文件锁，进程退出时由系统释放；
// 拿不到锁时立即返回 ErrLocked，不等待。
func Open(path string) (*Dir, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, err
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(abs); err == nil && fi.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(abs, 0o700); err != nil {
				return nil, fmt.Errorf("data directory %s is accessible to other users and can't be restricted: %w", abs, err)
			}
		}
	}
	f, err := os.OpenFile(filepath.Join(abs, LockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	got, err := filelock.TryLock(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("can't lock %s (is the data directory on a network share?): %w", filepath.Join(abs, LockFile), err)
	}
	if !got {
		f.Close()
		return nil, fmt.Errorf("%w (%s)", ErrLocked, abs)
	}
	return &Dir{path: abs, lock: f}, nil
}

// Path 是数据目录的绝对路径。
func (d *Dir) Path() string { return d.path }

// File 是数据目录里名为 name 的文件的路径。
func (d *Dir) File(name ...string) string {
	return filepath.Join(append([]string{d.path}, name...)...)
}

// Close 释放 daemon.lock。
func (d *Dir) Close() error {
	if d.lock == nil {
		return nil
	}
	filelock.Unlock(d.lock)
	err := d.lock.Close()
	d.lock = nil
	return err
}

// Instance 是 instance.json：第一次启动时生成，之后不变。
type Instance struct {
	Version   int       `json:"version"`
	ID        string    `json:"instanceId"`
	CreatedAt time.Time `json:"createdAt"`
}

// Instance 读 instance.json；不存在时生成并写入。
func (d *Dir) Instance() (Instance, error) {
	var in Instance
	p := d.File(InstanceFile)
	found, err := ReadJSON(p, &in)
	if err != nil {
		return in, err
	}
	if found && in.ID != "" {
		return in, nil
	}
	if found {
		return in, fmt.Errorf("%s has no instanceId", p)
	}
	in = Instance{Version: FormatVersion, ID: "inst_" + RandomID(16), CreatedAt: time.Now().UTC().Truncate(time.Second)}
	return in, WriteJSON(p, in, 0o600, atomicfile.Generational)
}

// SecretKey 读 secret.key（32 字节，0600）；不存在时生成。存在但长度不对时报错，
// 由调用方拒绝启动：重新生成会让已有的密文全部解不开。
func (d *Dir) SecretKey() (key []byte, created bool, err error) {
	p := d.File(SecretFile)
	b, err := steady.ReadFile(p)
	switch {
	case err == nil && len(b) == KeySize:
		return b, false, nil
	case err == nil:
		return nil, false, fmt.Errorf("%s is %d bytes, want %d; it may be damaged (restore it from a backup)", p, len(b), KeySize)
	case !errors.Is(err, fs.ErrNotExist):
		return nil, false, fmt.Errorf("can't read %s: %w", p, err)
	}
	key = make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	if err := steady.WriteFile(p, key, 0o600); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// Runtime 是 runtime.json：每次启动写入实际监听的地址，桌面端和 e2e 测试靠它找端口。
type Runtime struct {
	Version       int       `json:"version"`
	PID           int       `json:"pid"`
	BirdieVersion string    `json:"birdieVersion"`
	APIVersion    string    `json:"apiVersion"`
	Listen        string    `json:"listen"`
	AdminListen   string    `json:"adminListen"`
	ControlSocket string    `json:"controlSocket"`
	StartedAt     time.Time `json:"startedAt"`
}

// WriteRuntime 写 runtime.json（覆盖上一次留下的）。
func (d *Dir) WriteRuntime(r Runtime) error {
	r.Version = FormatVersion
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return steady.WriteFile(d.File(RuntimeFile), append(b, '\n'), 0o600)
}

// RemoveRuntime 删除 runtime.json。
func (d *Dir) RemoveRuntime() error {
	err := os.Remove(d.File(RuntimeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// ReadRuntime 读数据目录 dir 下的 runtime.json；不需要持有锁（桌面端、测试用）。
func ReadRuntime(dir string) (Runtime, error) {
	var r Runtime
	b, err := os.ReadFile(filepath.Join(dir, RuntimeFile))
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

// VersionError：文件的格式版本不是这个 birdied 认识的。
type VersionError struct {
	Path    string
	Version int
}

func (e *VersionError) Error() string {
	if e.Version > FormatVersion {
		return fmt.Sprintf("%s has format version %d, written by a newer birdied (this one reads %d); upgrade birdied", e.Path, e.Version, FormatVersion)
	}
	return fmt.Sprintf("%s has unknown format version %d", e.Path, e.Version)
}

// ReadJSON 读一个带 "version" 的 JSON 状态文件到 v。文件不存在时 found 为 false、err 为 nil；
// 存在但读不出（连 .bak 也不行）、或者版本不认识时返回错误，绝不当作空。
func ReadJSON(path string, v any) (found bool, err error) {
	b, err := atomicfile.Read(path, lastgood.JSON)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	var head struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return true, fmt.Errorf("%s: %w", path, err)
	}
	if head.Version != FormatVersion {
		return true, &VersionError{Path: path, Version: head.Version}
	}
	if err := json.Unmarshal(b, v); err != nil {
		return true, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// WriteJSON 原子地写一个 JSON 状态文件。v 要自己带 "version" 字段（值为 FormatVersion）。
func WriteJSON(path string, v any, perm fs.FileMode, mode atomicfile.Mode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	var head struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal(b, &head); err != nil || head.Version == nil || *head.Version != FormatVersion {
		return fmt.Errorf("store: %s must carry \"version\": %d", filepath.Base(path), FormatVersion)
	}
	return atomicfile.Write(path, append(b, '\n'), perm, lastgood.JSON, mode)
}

// RandomID 是 n 个随机的小写字母和数字（约 5.2 bit 一个），用作各种 id。
func RandomID(n int) string {
	const alphabet = "0123456789abcdefghjkmnpqrstvwxyz" // Crockford base32，去掉易混的 i l o u
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand 不会失败（Go 1.24 起失败时直接崩溃）
	}
	for i := range b {
		b[i] = alphabet[b[i]&31]
	}
	return string(b)
}
