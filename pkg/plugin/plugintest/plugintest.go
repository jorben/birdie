// Package plugintest 是所有插件都要通过的一致性测试，用假的厂商服务器运行。
//
// M1 只放一个最小骨架（授权 → 列模型 → 一次流式请求），完整的套件在 M3
// （docs/m1/01-plan.md §9.1）。
package plugintest
