# 08 · 界面、命令行与运维

> 设计文档：`gui-shell.md`、`sync-backup.md`、`tui-driving.md`；用户参考 `docs/reference.md`。

## 1. 桌面 GUI 与 Web（internal/gui，5.1 万行 Go + 15 MB 前端资源）

- **宿主**：Wails v3，提供托盘（菜单栏）图标、点击弹出的紧凑面板、常规窗口；支持单实例交接、`magpie://` 链接（导入、插件）、登录时启动。
- **前后端通信**：前端是 `assets/` 下的原生 JS（`app.js` + 约 150 个 JS 文件，**不用框架、不用打包器**），通过同一个 handler 上的 `/api/*` JSON API 和 Go 通信（`api.go` 约 110 条路由，另有 library、providers、usage、plugins、sessions、masking、memory 等分文件）。不用 Wails 的 binding 生成器。
- **后端**：`startBackend` 在本进程里启动网关；如果已经有其他 magpie 在服务，就只显示对方的状态。
- **页面**：Agents、Providers、Routing、Usage、Sessions、Library、Plugins、Settings（隐私、网络与共享、额度提醒……）；插件页面放在 `assets/plugins/<id>/`，由 `kernel.js` 加载。
- **Web 模式**：`magpie web` 在浏览器里提供同一套页面，用一次性运行 key 登录，支持 Passkey、LazyCat 盒子登录；App 也可以开“浏览器访问”。
- **nogui 构建**：`-tags nogui` 去掉 Wails，只保留 Web 和终端能力（`settingsapi` 独立出来，就是为了让 nogui 也能保存设置）。
- **i18n**：`i18n.js` 加 `internal/uilang`。
- 平台细节非常多（macOS Dock、Windows WebView2、Omarchy 主题、托盘图标动画等），占了大量代码。

## 2. TUI（internal/tui，6k 行）

bubbletea 实现。每个 Agent 一行，方向键选字段、回车修改；另有 providers、usage、路由组、会话、资料库页面（数字键 1–6 切换）。`magpie tui` 退出时如果还有 Agent 连着网关，会把网关交给系统服务继续跑。

## 3. CLI（internal/cli，2.8 万行）

主要子命令（`cli/main.go`）：

| 分类 | 命令 |
| --- | --- |
| 界面 / 服务 | `app`/`gui`、`tray`、`panel`、`web`、`tui`、`serve`、`daemon`、`autostart` |
| Agent | `magpie <agent> [model]`、`<agent> disconnect`、`agents`、`agent`、`claude run`（`claude-magpie`）、`agy run` |
| Provider / 模型 | `provider(s)`（add/set/models/refresh-every…）、`presets`、`model(s)`（id、tier、context-cap…）、`import` |
| 路由组 | `group(s)`（add/set/rule/share/auto…） |
| 账号与额度 | `accounts`（含 discovery on/off）、`quota`、`usage`、`gateway-key`/`keys`、`lan`、`https`、`mtls`、`tls` |
| 资料库 / 插件 | `library`、`plugin`（add/login/options…）、`tool`（直接调用生图、识图、搜索）、`search`、`mcp <server>`、`artifacts`、`fast-tools` |
| 方案 | `save`、`use`、`profiles`、`ls`、`rm`、`rename`、`restore` |
| 设置 / 维护 | `settings list|get|set|reset`、`status`、`statusline`、`sessions`、`backup`、`sync`/`webdav`、`data`、`update`、`uninstall`、`licenses`、`claude-code install` |
| 内部辅助进程 | `claude-tui-helper`、`tui-helper`、`run-code-helper`、`claude-mcp-helper`、tuitools 的 MCP |

CLI 改完配置文件后，通过信号或文件监听通知正在运行的网关（`signal_gateway.go`）。

## 4. 更新与分发

- `internal/update`：从 `usemagpie.ai/api/latest` 查最新版本（发布物在 GitHub `yetone/magpie-releases`），按 SHA-256 校验；macOS 版还要检查签名团队一致。替换自身后用 `internal/handoff` 交接监听 socket，**端口不中断**。
- 安装：`install.sh`（`site/public`）、Nix、`go install`、Docker（`ghcr.io/yetone/magpie`）、Termux。
- `internal/daemon`：systemd user unit 或 launchd agent；`internal/autostart`：登录后启动托盘；`internal/shortcut`：Windows 开始菜单快捷方式。
- `internal/uninstall`：先还原 Agent，再清理文件。

## 5. 共享与多机

| 能力 | 说明 | 源码 |
| --- | --- | --- |
| 局域网共享 | 监听 `0.0.0.0`，给每个客户端发命名网关 key，各自设限额 | `gateway/lan.go`、`internal/access`、`internal/budget` |
| HTTPS / mTLS | 自带 CA，按设备签发客户端证书，可吊销 | `internal/mtls` |
| OIDC 换 key | CI（如 GitHub Actions）用 OIDC token 换短期网关 key | `internal/oidc` |
| 远程 magpie | 笔记本使用台式机 magpie 的 provider、账号和组 | `provider/remote*.go`、`gateway/remote*.go` |
| 备份 | 用口令加密打包设置（provider、设置、方案、Agent 模型、资料库；登录信息可选） | `internal/backup` |
| 同步 | WebDAV / S3 / GitHub 仓库，分 5 部分合并，每几分钟同步一次 | `internal/davsync` |
| 代理 | 设置 → `*_PROXY` → 系统代理（macOS / Windows / GNOME / KDE），每个 key / 账号还可以单独设代理 | `internal/netproxy` |
| 出口检测 | 检查 Claude 订阅请求的出口地区是否在支持列表里 | `internal/egress` |

## 6. 遥测与云端（site/）

正式版每天上报一次匿名使用数据（PostHog，`internal/stats`），可以关闭，也认 `DO_NOT_TRACK=1`。usemagpie.ai 的 Cloudflare Worker 负责：路由组 / 指令 / Artifact 分享、插件统计、图标代理（`/api/icon`，避免泄露用户 IP）、合作伙伴跳转统计、文档和安装脚本。

## 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- GUI 体量大，而且和所有包耦合。建议 birdie 第一期只做 **CLI + 无头 serve**（也就是 magpie 的 `nogui` 形态），界面后补或另起。
- 热更新、socket 交接、守护进程、同步、mTLS、OIDC、远程 magpie 都属于运维增强，可以后置。
