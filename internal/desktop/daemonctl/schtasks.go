package daemonctl

import (
	"html"
	"strings"
	"unicode/utf16"
)

// taskXML 是任务计划的任务定义（§5.2）：
//   - 触发器是当前用户登录（UserId 写明是谁），不需要管理员权限的 LogonType=InteractiveToken、
//     RunLevel=LeastPrivilege；
//   - ExecutionTimeLimit=PT0S：不限时（默认 72 小时，到点会结束 Daemon）；
//   - 失败时每分钟重启一次，最多 3 次（Interval 最短 PT1M）；
//   - 电池供电时照常运行；同一个任务已经在运行时不再启动第二个。
//
// Daemon 是 birdiedw.exe（-H windowsgui），在用户的登录会话里运行时不弹控制台窗口。
func taskXML(def Definition, userID string) string {
	e := html.EscapeString
	args := make([]string, len(def.Args))
	for i, a := range def.Args {
		args[i] = quoteWindowsArg(a)
	}
	return `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Author>birdie</Author>
    <Description>` + e(oneLine(def.Description)+" ("+marker(DefinitionVersion)+")") + `</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>` + e(userID) + `</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>` + e(userID) + `</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>false</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>3</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + e(def.Exe) + `</Command>
      <Arguments>` + e(strings.Join(args, " ")) + `</Arguments>
    </Exec>
  </Actions>
</Task>
`
}

// utf16File 是 schtasks /Create /XML 读的文件：UTF-16 LE 加 BOM，和 XML 声明的编码一致。
// 环境变量（出站代理）不能写进任务，由 birdiedw 从 --env-file 读（见 local.go）。
func utf16File(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 2+2*len(u))
	out[0], out[1] = 0xFF, 0xFE
	for i, c := range u {
		out[2+2*i] = byte(c)
		out[3+2*i] = byte(c >> 8)
	}
	return out
}
