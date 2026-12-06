package app

import (
	"embed"
	"io/fs"
	"sort"
)

// 内置的 Agent 声明（§7.2、§7.4）：编在桌面端里，随版本更新，不需要确认。W8 加入首批 4 个。
//
//go:embed agents
var builtinFS embed.FS

// BuiltinAgents 是内置声明的内容，按文件名排序。
func BuiltinAgents() [][]byte {
	names, _ := fs.Glob(builtinFS, "agents/*.agent.json")
	sort.Strings(names)
	var out [][]byte
	for _, n := range names {
		b, err := builtinFS.ReadFile(n)
		if err == nil {
			out = append(out, b)
		}
	}
	return out
}
