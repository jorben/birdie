//go:build !linux

package app

// trayHostAvailable：macOS 的菜单栏和 Windows 的通知区域总在。
func trayHostAvailable() bool { return true }
