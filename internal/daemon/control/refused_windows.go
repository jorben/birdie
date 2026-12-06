package control

import (
	"errors"
	"syscall"
)

// Windows 把拒绝连接报成 WSAECONNREFUSED（10061），syscall.ECONNREFUSED 匹配不上
// （magpie 的教训）。socket 文件不存在的情况由调用方按 fs.ErrNotExist 处理。
const wsaECONNREFUSED = syscall.Errno(10061)

func isRefused(err error) bool {
	return errors.Is(err, wsaECONNREFUSED) || errors.Is(err, syscall.ECONNREFUSED)
}
