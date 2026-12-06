// Package localhost 是本地 Agent 管理：Agent 抽象、stash 和文件快照、applied、漂移、
// 接入和断开、地址和模型列表的同步。只改写 Agent 的配置，不读任何凭证（D20）。
// W7 实现，见 docs/m2/01-plan.md §7.1、§7.3。
package localhost
