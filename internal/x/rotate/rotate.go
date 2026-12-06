// Package rotate 是按大小轮转的日志文件（docs/m1/01-plan.md §4.1 的 --log-file）。
// launchd 不轮转、Windows 任务计划不收集 stderr，本地服务要靠它留日志。
package rotate

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Writer 把日志写到 Path；超过 MaxSize 时把 Path 改名为 Path.1（原来的 .1 变 .2 …），
// 最多保留 Keep 份旧文件。并发安全。
type Writer struct {
	Path    string
	MaxSize int64
	Keep    int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open 打开（追加）日志文件。
func Open(path string, maxSize int64, keep int) (*Writer, error) {
	w := &Writer{Path: path, MaxSize: maxSize, Keep: keep}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Writer) open() error {
	f, err := os.OpenFile(w.Path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	w.f, w.size = f, fi.Size()
	return nil
}

// Write 写一条日志；写之前超出上限就先轮转。
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return 0, os.ErrClosed
	}
	if w.size > 0 && w.size+int64(len(p)) > w.MaxSize {
		if err := w.rotate(); err != nil {
			// 轮转失败时继续写当前文件，不丢日志
			fmt.Fprintf(os.Stderr, "birdied: rotate %s: %v\n", w.Path, err)
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *Writer) rotate() error {
	if err := w.f.Close(); err != nil {
		return err
	}
	w.f = nil
	for i := w.Keep; i >= 1; i-- {
		src := w.Path
		if i > 1 {
			src = fmt.Sprintf("%s.%d", w.Path, i-1)
		}
		dst := fmt.Sprintf("%s.%d", w.Path, i)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		_ = os.Remove(dst) // Windows 上 rename 不覆盖已有文件
		if err := os.Rename(src, dst); err != nil {
			_ = w.open()
			return err
		}
	}
	if w.Keep < 1 {
		_ = os.Remove(w.Path)
	}
	return w.open()
}

// Close 关闭文件。
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}
