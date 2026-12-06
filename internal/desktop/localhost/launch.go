package localhost

import (
	"strings"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
)

// EnvFile 是 launch 方式的 Agent 的 env 文件（声明里第一个 birdie 独占的 env 格式的文件）：地址和 key 在里面，
// 不上命令行（§7.2）。没有时返回 ""。
func (m *Manager) EnvFile(a *agentdecl.Agent) string {
	files, err := a.Files(m.Env)
	if err != nil {
		return ""
	}
	for i, f := range a.Decl.Files {
		if f.Owned && f.Format == "env" {
			return files[i]
		}
	}
	return ""
}

// LaunchLine 是给用户复制的一行启动命令：先从 env 文件读地址和 key，再运行 argv（§7.4 的 agy）。
// shell 是 "posix"（sh、bash、zsh）或 "powershell"。POSIX 在子 shell 里读，不改当前 shell 的环境。
func LaunchLine(argv []string, envFile, shell string) string {
	if shell == "powershell" {
		q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		args := make([]string, len(argv))
		for i, a := range argv {
			args[i] = q(a)
		}
		cmd := "& " + strings.Join(args, " ")
		if envFile == "" {
			return cmd
		}
		return "Get-Content " + q(envFile) + ` | ForEach-Object { if ($_ -match '^\s*([A-Za-z_][A-Za-z0-9_]*)=(.*)$') { Set-Item "env:$($matches[1])" $matches[2].Trim('"') } }; ` + cmd
	}
	q := func(s string) string {
		if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@+") == "" {
			return s
		}
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	args := make([]string, len(argv))
	for i, a := range argv {
		args[i] = q(a)
	}
	if envFile == "" {
		return strings.Join(args, " ")
	}
	return "(set -a; . " + q(envFile) + "; set +a; exec " + strings.Join(args, " ") + ")"
}
