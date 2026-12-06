package proc

import "testing"

// 没有控制台时（从资源管理器启动的桌面端）带 CREATE_NO_WINDOW，已有的标志保留；有控制台时不动。
func TestHide(t *testing.T) {
	defer func(f func() bool) { hasConsole = f }(hasConsole)
	hasConsole = func() bool { return false }
	cmd := Command("birdied.exe", "version")
	if cmd.SysProcAttr == nil {
		t.Fatal("no SysProcAttr")
	}
	cmd.SysProcAttr.CreationFlags |= 0x200 // CREATE_NEW_PROCESS_GROUP，之后的调用不能把它去掉
	hide(cmd)
	if f := cmd.SysProcAttr.CreationFlags; f&createNoWindow == 0 || f&0x200 == 0 {
		t.Fatalf("flags %#x", f)
	}
	hasConsole = func() bool { return true }
	if cmd := Command("birdied.exe"); cmd.SysProcAttr != nil && cmd.SysProcAttr.CreationFlags&createNoWindow != 0 {
		t.Fatal("hid a child that can share the console")
	}
}
