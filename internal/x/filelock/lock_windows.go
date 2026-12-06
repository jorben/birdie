// Ported from magpie (https://github.com/yetone/magpie, MIT License,
// Copyright (c) 2026 yetone). See THIRD_PARTY_NOTICES.

package filelock

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

// birdie：magpie 这里用 golang.org/x/sys/windows；为了不引入第三方依赖，
// 直接从 kernel32 调 LockFileEx / UnlockFileEx，行为相同。

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx   = kernel32.NewProc("LockFileEx")
	procUnlockFileEx = kernel32.NewProc("UnlockFileEx")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errorLockViolation      = syscall.Errno(33)
)

// TryLock takes f's lock when no other process (or other handle of the
// file) holds it.
func TryLock(f *os.File) (bool, error) {
	ol := new(syscall.Overlapped)
	r, _, err := procLockFileEx.Call(f.Fd(), lockfileExclusiveLock|lockfileFailImmediately, 0, 1, 0, uintptr(unsafe.Pointer(ol)))
	if r != 0 {
		return true, nil
	}
	if errors.Is(err, errorLockViolation) {
		return false, nil
	}
	return false, err
}

// Unlock lets f's lock go.
func Unlock(f *os.File) {
	ol := new(syscall.Overlapped)
	procUnlockFileEx.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(ol)))
}
