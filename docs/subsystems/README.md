# 子系统设计文档

M1（Daemon）各部分的实际设计，和 [M1 计划](../m1/01-plan.md) 不同的地方都写在对应文档里。

| 文档 | 内容 | 代码 |
| --- | --- | --- |
| [store.md](store.md) | 数据目录、原子写、读失败时的回退、`secret.key` 和凭证加密 | `internal/daemon/store`、`internal/x/atomicfile` |
| [auth.md](auth.md) | 管理 header（多组）、推理面 API Key | `internal/daemon/auth` |
| [daemon-server.md](daemon-server.md) | 两个端口和控制 socket、启动和优雅退出、运维子命令、`/info`、`/events` | `internal/daemon/server`、`api`、`control`、`pkg/birdied` |
| [providers-catalog.md](providers-catalog.md) | provider、预设、模型列表、测试连接、出站代理、models.dev 模型目录 | `internal/daemon/provider`、`catalog`、`outbound`、`models` |
| [gateway.md](gateway.md) | 推理面路由、模型名解析、四种协议的转换、推理状态的往返 | `internal/daemon/gateway`、`wire` |
| [routing.md](routing.md) | 候选、回退、冷却、亲和、并发、心跳、首字节前的等待上限、路由 trace | `internal/daemon/routing`、`gateway/route.go` |
| [groups.md](groups.md) | 路由组和自动发现组 `auto/<model>` | `internal/daemon/group` |
| [usage.md](usage.md) | 用量账本、汇总、保留期 | `internal/daemon/usage` |
| [settings.md](settings.md) | 实例级设置 | `internal/daemon/settings` |
| [plugins.md](plugins.md) | `pkg/plugin` v0 接口和插件宿主 | `pkg/plugin`、`internal/daemon/account` |
| [build.md](build.md) | `birdie-build` 和发版检查 | `cmd/birdie-build` |
| [edit.md](edit.md) | 保格式编辑 JSON/JSONC/TOML/YAML/env，按文件变化缓存 | `pkg/edit`、`internal/x/filememo` |
| [instances.md](instances.md) | 实例列表、管理 header 存钥匙串（含文件兜底）、连接与 SSE、兼容性、401 时 rotate | `internal/desktop/instances`、`daemonctl/cli.go` |
| [daemonctl.md](daemonctl.md) | 本地 Daemon：用户级服务（launchd、systemd、任务计划）、安装、探测、升级和回滚、卸载、出站代理 | `internal/desktop/daemonctl`、`proc` |
| [agents.md](agents.md) | Agent 声明（D37）和引擎：路径限制、读写、试写差异；接入、换模型、漂移、断开、同步；stash 和 applied | `pkg/agentdecl`、`internal/desktop/agentdecl`、`localhost` |
| [pages.md](pages.md) | 页面：数据加载和刷新、错误和冲突、离线；Providers、模型、路由组、路由、用量、API Key、设备、设置 | `internal/desktop/pages`、`ui/widgets.go`、`test/desktop` |
| [release.md](release.md) | 安装包和里面的 `birdied`、图标、Windows 卸载钩子、自动更新和预发布版本、发版 workflow、每次推送的打包检查 | `mygo.config.ts`、`scripts/`、`packaging/`、`.github/workflows/release.yml`、`app/updates.go` |
| [desktop-shell.md](desktop-shell.md) | 桌面端外壳：正式版和 dev 构建、目录、单实例、托盘、`desktop/ui`、文案、兜底字体、界面刷新的延迟 | `internal/desktop/app`、`ui`、`pages`、`locales`、`internal/x/appdirs` |

测试的分布见 [M1 计划](../m1/01-plan.md) §10；M1 的验收结果见 [../m1/08-acceptance.md](../m1/08-acceptance.md)。

桌面端（M2）按 [M2 计划](../m2/01-plan.md) 逐个工作包实现，做完的部分写在上表里（从 `desktop-shell.md` 起）。
