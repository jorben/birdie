// Package edit 是保格式编辑 JSON、JSONC、TOML、YAML、env 文件：保留注释、顺序、缩进、BOM、
// 换行符，只改指定的键；解析失败时原文件不动。Agent 接入的基础。
// 移植自 magpie internal/edit，W2 实现，见 docs/m2/01-plan.md §3、docs/m2/02-lessons.md §1。
package edit
