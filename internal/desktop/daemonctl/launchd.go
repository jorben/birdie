package daemonctl

import (
	"html"
	"strings"
)

// plistText 是 launchd 用户代理的定义（参照 magpie internal/daemon/launchd.go）：
//   - RunAtLoad：登录时启动；
//   - KeepAlive.SuccessfulExit=false：只在异常退出时重启，birdied stop 让它正常退出后不会被拉起来；
//   - ThrottleInterval 5 秒：连续崩溃时不刷屏；
//   - ProcessType=Standard：Background 会被系统降速，而 Daemon 在交互式 Agent 的请求路径上（magpie #2961）；
//   - 标准输出、错误写到 logFile：Daemon 自己的日志在 --log-file，这里收的是启动失败之类的输出。
func plistText(def Definition, logFile string) string {
	s := func(v string) string { return "<string>" + html.EscapeString(v) + "</string>" }
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- Written by birdie; removed when the local daemon is uninstalled. ` + marker(DefinitionVersion) + ` -->
<plist version="1.0">
<dict>
	<key>Label</key>` + s(def.Name) + `
	<key>ProgramArguments</key>
	<array>` + s(def.Exe))
	for _, a := range def.Args {
		b.WriteString(s(a))
	}
	b.WriteString(`</array>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key>
	<dict><key>SuccessfulExit</key><false/></dict>
	<key>ThrottleInterval</key><integer>5</integer>
	<key>ProcessType</key><string>Standard</string>
	<key>StandardOutPath</key>` + s(logFile) + `
	<key>StandardErrorPath</key>` + s(logFile) + `
`)
	if len(def.Env) > 0 {
		b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
		for _, kv := range def.Env {
			k, v, _ := strings.Cut(kv, "=")
			b.WriteString("\t\t<key>" + html.EscapeString(k) + "</key>" + s(v) + "\n")
		}
		b.WriteString("\t</dict>\n")
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}
