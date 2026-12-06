package ui

import (
	"bytes"
	_ "embed"
	"os/exec"
	"runtime"

	mui "github.com/egoist/mygo/ui"
)

// fallbackCJK 是兜底的中文字体：Noto Sans SC 的子集（fonts/README.md）。
//
//go:embed fonts/NotoSansSC-Subset.otf
var fallbackCJK []byte

// EnsureCJKFont 在系统找不到中文字体时注册内嵌的子集字体，返回是否注册了（docs/m2/01-plan.md §4.2）。
//
// 只在 Linux 上可能注册：macOS 和 Windows 一定自带中文字体。Linux 上 MyGo 用 Pango 排版，
// 字体由 fontconfig 找；没有中文字体时中文是整段空白（W14 发现第 1 条）。注册的字体进入
// fontconfig 的应用字体，缺字形时由它补上，不需要改主题的字体族。
// 在 mygo.App.Run 之前调用（主线程以外也可以）。
func EnsureCJKFont() (bool, error) {
	if runtime.GOOS != "linux" || systemHasCJK() {
		return false, nil
	}
	if err := mui.RegisterFont(fallbackCJK, ""); err != nil {
		return false, err
	}
	return true, nil
}

// systemHasCJK 问 fontconfig 有没有覆盖中文的字体。没有 fc-list 时按没有处理：多注册一个字体
// 不要紧，中文空白要紧。
func systemHasCJK() bool {
	out, err := exec.Command("fc-list", ":lang=zh", "family").Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}
