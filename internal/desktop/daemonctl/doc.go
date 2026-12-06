// Package daemonctl 管理本地 Daemon：用户级服务（launchd、systemd --user、任务计划）的安装、
// 启动、停止、升级和回滚、卸载，端口冲突，出站代理，日志。
// W4 实现，见 docs/m2/01-plan.md §5。
package daemonctl
