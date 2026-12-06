// Package locales 是桌面端的界面文案：ARB 格式的 en.json（源语言，带每条的说明）、zh-Hans.json，
// 以及 go tool mygo generate 生成的 catalog_gen.go（生成后提交，go build、go test 不需要 CLI）。
// 页面按这一帧的语言取：locales.In(c.Locale()).Xxx()。只被桌面端引用；Daemon 的日志和错误信息是英文。
// 见 docs/m2/01-plan.md §2 的“文案（i18n）”和 docs/subsystems/desktop-shell.md。
package locales
