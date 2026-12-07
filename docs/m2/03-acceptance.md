# M2 验收笔记

> 2026-12-07。对照 [01-plan.md](01-plan.md) §1.1 的七条完成标准和 §10 的工作包。设计见 [../subsystems/](../subsystems/README.md)。M2 是无人值守推进的：需要用户的 Windows、Linux 实机和 Apple 签名凭据的项写明了阻塞，其余都在本机（macOS arm64）、容器（Ubuntu 24.04）和 CI（三个平台的 runner）上实测。

## 1. 完成标准

| # | 标准 | 状态 | 依据 |
| --- | --- | --- | --- |
| 1 | 只用桌面端走完一遍：装好桌面端后不开终端、不改文件，装本地 Daemon、从预设添加 provider、接入一个 Agent，Agent 完成一次带工具调用的任务 | **macOS 通过（有两处由 API 代劳，见右）；Windows、Linux 实机阻塞** | macOS（本机，dev 和正式版身份的应用各走过）：向导装本地 Daemon（launchd 服务，正式版的管理 header 进了系统钥匙串）；Agents 页接入 Claude Code（配置写对，一次请求后卡片上出现“最近一次请求”，路由页出现它的 trace）和 agy，agy 用页面给的启动命令在沙箱主目录里跑“运行 calc.js、修两处 bug、再运行”，经 birdie 调用工具完成；断开后它写的两个文件删除、key 吊销。**代劳的两处**：真实窗口里的自动化工具（mygo-automation）点不开原生弹出菜单，provider 是经管理 API 加的，接入时用了默认模型；“从预设添加 provider”和“选模型”在 `test/desktop`（`ui.Tester` 渲染真实页面、真实 `birdied`）里覆盖。Linux 上同一套页面在容器里由 `test/desktop`、真实 Agent 由 W8 的容器验收覆盖，Windows 由 CI 覆盖；**三个平台用真实 Agent 走完第 1 条是 W12 的实机项** |
| 2 | 4 个 Agent 的完整生命周期：接入、换模型、发现漂移、断开（逐字节还原 / 只还原 birdie 的键）、key 吊销 | **通过**（三个平台实机复核在 W12） | 每个 Agent 一份真实格式的配置的 fixture 测试（`internal/desktop/agents`，三个平台的 CI）；容器里 Claude Code、Codex CLI、OpenCode、agy 四个真实 Agent 用桌面端同一套代码接入、完成任务、断开后逐字节还原（[agents.md](../subsystems/agents.md)）；macOS 本机 agy 接入和断开（上一行） |
| 3 | 管理操作不再需要 curl（§6.1 的对照表） | **通过** | `test/desktop` 在真实 `birdied` 上走通 Providers、模型、路由组、路由、用量、API Key、设备、设置的每个主要操作（[pages.md](../subsystems/pages.md)）。桌面端没用到的管理 API 只有 M3 的范围（插件、订阅账号，见 §4） |
| 4 | 本地 Daemon 的生命周期：安装、端口被占时另选、升级（等没有进行中的请求）、卸载（先还原 Agent）、dev 和正式版并存，三个平台 | **通过**（实机复核在 W12） | `daemonctl` 的真实服务测试在三个平台的 CI 上装真的 launchd / systemd `--user` / 任务计划服务（`TestLocalLifecycle`、`TestTwoServicesSideBySide`）；端口另选、升级回滚、`ErrBusy` 有单测；卸载先还原 Agent 由 `TestUninstallCleanup` 和真实窗口验证；Windows 安装包静默安装、卸载时 `--uninstall-cleanup` 删掉桌面端数据由 CI 的 `installer (windows)` 验证；macOS 上 dev 和正式版的服务、端口、数据目录、钥匙串条目各自独立 |
| 5 | Windows、Linux 实机检查（输入法、托盘、真实窗口、Linux 钥匙串、中文字体） | **阻塞：需要用户的机器** | 见 §3。能在没有实机时做的已经做了：Linux 没有中文字体时的兜底字体（CI 的 `TestCJKFallbackRenders`、容器）、没有托盘宿主时关闭即退出（容器里实测）、两个平台的页面截图（CI 产物 `desktop-shots-*`） |
| 6 | Agent 可以用声明扩展：内置 Agent 完全由声明表达；第三方声明放进用户目录、确认后能接入、换模型、断开；越界、冲突的声明被拒绝 | **通过** | 四个内置 Agent 都完全由声明表达（Codex 的模型目录用生成器）；`TestWizardAndAgents` 里用户目录的声明确认前不出现、确认后能接入；`agentdecl` 的测试覆盖路径越界、禁区、id 和文件冲突（[agents.md](../subsystems/agents.md)） |
| 7 | 发布：三个平台的安装包和自动更新都可用；`apiVersion` 仍是 `0.x` | **通过** | `v0.2.0-rc.1`、`rc.2` 由 `release.yml` 发布（[release.md](../subsystems/release.md)）；安装和启动：macOS（当时是 ad hoc）、Linux（`install.sh` 和 `deb`，容器）、Windows（CI runner）；自动更新见 §2 的 W11。用户加上五个 `APPLE_*` secret 后，带 `sign` 的试运行用 Developer ID 签名并公证了两个架构的 `.app` 和 `.dmg`，`stapler validate` 通过（§2 的 W11）。`apiVersion` 是 `0.3` |

## 2. 工作包

| # | 工作包 | 状态 | 设计 / 笔记 |
| --- | --- | --- | --- |
| W0 | 准备 | 完成 | [02-lessons.md](02-lessons.md) |
| W1 | 外壳与 `desktop/ui` | 完成 | [desktop-shell.md](../subsystems/desktop-shell.md) |
| W2 | `pkg/edit` 与 `filememo` | 完成 | [edit.md](../subsystems/edit.md) |
| W3 | 实例层 | 完成 | [instances.md](../subsystems/instances.md) |
| W4 | 本地 Daemon 管理 | 完成 | [daemonctl.md](../subsystems/daemonctl.md)、[daemon-server.md](../subsystems/daemon-server.md) |
| W5、W6 | 页面 | 完成 | [pages.md](../subsystems/pages.md) |
| W7 | Agent 管理核心与声明引擎 | 完成 | [agents.md](../subsystems/agents.md) |
| W8 | 4 个 Agent | 完成；容器里真实 Agent 验收 | [agents.md](../subsystems/agents.md) |
| W9 | Agents 页与首次运行向导 | 完成 | [pages.md](../subsystems/pages.md) |
| W10 | 卸载与桌面集成收尾 | 完成 | [desktop-shell.md](../subsystems/desktop-shell.md) |
| W11 | 打包与发布 | 完成 | [release.md](../subsystems/release.md)；自动更新和 macOS 签名见下 |
| W12 | 实机检查与真实 Agent 验收 | **阻塞**：需要用户的 Windows、Linux 机器 | §3 |
| W13 | 收尾 | 完成，正式版 `v0.2.0` 等 W12 | 本文 |

**W11 的自动更新**：`rc.1` 装好后打开自动下载（MyGo 更新插件的 `updater.json`），先关着“接收预发布版本”运行，再打开它运行。三个平台结果一样：关着时不动（预发布版不是 latest，没有可更新的）；打开后检查、下载、换上 `rc.2`，再启动就是 `version=0.2.0-rc.2 dev=false`，包里的 `birdied` 也是 `v0.2.0-rc.2`。macOS 在本机（`~/Applications`，换包在应用退出后，换完签名校验通过），Linux 在容器里（`install.sh` 装的 `~/.local/birdie.app`），Windows 在 CI runner 上（`.github/workflows/update-check.yml`，手动运行，安装包装的 `%LOCALAPPDATA%\Programs\birdie`）。Windows 第一次没更新：打开预发布版本后 MyGo 不带 token 调 GitHub API（每个 IP 每小时 60 次），runner 共用的出口 IP 用完了额度；第二次时还剩 9 次，更新成功。用户的应用每天只查一次，碰到的可能很小，碰到时下次检查照常

## 3. W12：需要实机的检查

| 项 | 平台 | 状态 |
| --- | --- | --- |
| 系统输入法（拼音候选框的位置和上屏） | 三个平台 | 待做（macOS 也要人工在真实窗口里试） |
| 托盘 | Windows、Linux | 待做；容器里确认了没有托盘宿主时关闭即退出 |
| 真实窗口：Windows 11 的 Mica 和自绘标题栏、150% 缩放；Linux 的标题栏、2x、中英混排对齐 | Windows、Linux | 待做 |
| 装有 GNOME Keyring 或 KWallet 的桌面上的钥匙串 | Linux | 待做；没有 Secret Service 时退回 0600 文件由测试覆盖 |
| 非管理员账户上安装；登录后本地 Daemon 自动启动且没有控制台窗口；Defender 不拦截 | Windows | 待做；CI runner 上静默安装和卸载通过（runner 是管理员账户） |
| GNOME 上没有托盘时关闭窗口的行为 | Linux | 待做（容器里的行为是关闭即退出） |
| 三个平台用真实 Agent 走完 §1.1 第 1、2 条 | 三个平台 | macOS 走过（§1 第 1 行）；Windows、Linux 待做 |
| 用 Apple 证书签名并公证的 macOS 安装包 | macOS | **通过**（2026-12-07，用户加上五个 `APPLE_*` secret 之后；见 §2 的 W11） |

## 4. 交给 M3：管理 API 定 `1.0` 之前的清单

**桌面端还没用到的管理 API**（`pkg/client` 里没有被 `internal/desktop` 调用的方法）：

| 接口 | 方法 | 说明 |
| --- | --- | --- |
| `/accounts*`、`/accounts/{id}/authorize`、`…/paste`、`…/cancel`、`…/settings` | `Accounts`、`Account`、`Authorize`、`PasteAuth`、`CancelAuth`、`DeleteAccount`、`SetAccountSettings` | 订阅账号和授权（M3 的插件页） |
| `/plugins*` | `Plugins`、`Plugin`、`UpdatePlugin` | 插件的确认和启用（M3）；M2 只在设置页“关于”里经 `/info` 只读显示插件列表 |
| `GET /groups/{id}` | `Group` | 路由组页用列表就够了 |
| `GET /healthz` | `Health` | 桌面端经 `daemonctl` 直接探测，不走 client |

**M2 里改过的管理 API 和 Daemon 接口**（`apiVersion` 0.1 → 0.3）：

- `0.2`（W4，`8718407`）：`birdied stop`（控制 socket `POST /control/v1/stop`，`--wait` / `--no-wait`，退出码 5 表示还在停）；`version`、`admin-header` 的 `--json`；`GET /keys` 的 `lastUsedAt`（内存里，`Keys.Verify` 时更新）。
- `birdied serve --env-file`（`fe86572`）：只接受出站代理变量，给 Windows 的任务计划用。
- `0.3`（`b4f11c6`）：`/usage/*` 的 `tz` 也接受 `±HH:MM` 偏移（Windows 上没有 IANA 时区名）。
- Windows 上多一个 `birdiedw.exe`（`-H windowsgui`），代替计划里的单个 GUI 程序加 `AttachConsole`（magpie #3737）。

## 5. 无人值守期间的决定和遗留

- **更新签名密钥**：W11 生成了 Ed25519 密钥对，私钥放进了仓库 secret `MYGO_UPDATER_PRIVATE_KEY`，本机副本在 `~/Library/Application Support/mygo/update-keys/birdie/`。**需要用户另存一份到密码管理器**：私钥丢了，已装的应用就再也收不到更新。
- **macOS 签名**：没有 Apple secret 时预发布版出 ad hoc 签名的包（说明里附安装方法），正式版直接失败。用户于 2026-12-07 加上了五个 `APPLE_*` secret，带 `sign` 的试运行验证通过；`rc.1`、`rc.2` 仍是 ad hoc 签名的（发在加 secret 之前），正式版 `v0.2.0` 会是签名并公证的。
- **误提交的二进制**：W7 的提交（`252333e`）把本地编的 `birdie-desktop`（19 MB）提交进了仓库，`54e95d7` 删掉并加进 `.gitignore`。没有改写历史（`master` 是公开的），仓库历史里留着这 19 MB。
- **本机装了 `makensis`**（Homebrew），本地打 Windows 安装包用。
- **正式版 `v0.2.0`**：只等 W12 的实机检查（Apple secret 已就绪），之后推 `v0.2.0`，验证后 `gh release edit v0.2.0 --prerelease=false --latest` 转正。
