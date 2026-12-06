// Package agentdecl 是 Agent 声明的执行引擎：加载和校验声明、路径限制（加载时和每次读写前）、
// config 和 launch 两种接入方式、模型列表的模板、生成器、确认和试写差异（D37）。
// 声明的类型在 pkg/agentdecl。W7 实现，见 docs/m2/01-plan.md §7.2。
package agentdecl
