package daemonctl

import "strings"

// unitText 是 systemd 用户服务的定义（参照 magpie internal/daemon/systemd.go）：Restart=on-failure，
// birdied stop 让它正常退出后不重启；WantedBy=default.target，用户登录后启动（不启用 linger，§5.2）。
func unitText(def Definition) string {
	var b strings.Builder
	b.WriteString("# Written by birdie; removed when the local daemon is uninstalled. " + marker(DefinitionVersion) + "\n")
	b.WriteString("[Unit]\nDescription=" + oneLine(def.Description) + "\n\n")
	b.WriteString("[Service]\nType=simple\nExecStart=" + unitQuote(def.Exe))
	for _, a := range def.Args {
		b.WriteString(" " + unitQuote(a))
	}
	b.WriteString("\nRestart=on-failure\nRestartSec=5\n")
	for _, kv := range def.Env {
		b.WriteString("Environment=" + unitQuote(kv) + "\n")
	}
	b.WriteString("\n[Install]\nWantedBy=default.target\n")
	return b.String()
}

// unitQuote 把 s 写成 unit 文件里的一个词：引号里 \ 和 " 要转义，% 是说明符的开头。
func unitQuote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", " ").Replace(s)
	return `"` + s + `"`
}

func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }
