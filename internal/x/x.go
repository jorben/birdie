// Package x 下放 Daemon 和桌面端共用、与业务无关的小工具（steady、lastgood、filelock 等）。
//
// 规则：internal/x 下的包不能 import internal/daemon 或 internal/desktop，由 internal/deptest 守住。
package x
