// Package app 是桌面端的启动部分：单实例、第二次启动时找回窗口、托盘、通知，
// 以及按 mygo.IsDev() 区分正式版和 dev 构建（应用名、数据目录、钥匙串、服务名、默认端口）。
// W1 实现，见 docs/m2/01-plan.md §2、§4.1。
package app
