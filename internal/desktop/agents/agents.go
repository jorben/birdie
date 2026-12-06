// Package agents 是内置的 Agent 声明（docs/m2/01-plan.md §7.4）：编在桌面端里，随版本更新，不需要确认。
// 首批 4 个都完全由声明表达，格式见 pkg/agentdecl；Codex 的模型目录用生成器 codex-model-catalog
// （internal/desktop/agentdecl/codex.go）。每份声明对照 magpie 的对应实现和 Agent 的官方行为写，
// 依据记在 docs/subsystems/agents.md。
package agents

import (
	"embed"
	"io/fs"
	"sort"
)

//go:embed decl/*.agent.json
var declFS embed.FS

// Builtin 是内置声明的内容，按文件名排序。
func Builtin() [][]byte {
	names, _ := fs.Glob(declFS, "decl/*.agent.json")
	sort.Strings(names)
	out := make([][]byte, 0, len(names))
	for _, n := range names {
		b, err := declFS.ReadFile(n)
		if err != nil {
			panic(err) // 编进二进制的文件读不出来是 bug
		}
		out = append(out, b)
	}
	return out
}
