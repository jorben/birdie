# 子系统：本地 Daemon 管理（`daemonctl`）

> 代码：`internal/desktop/daemonctl`、`internal/desktop/proc`；Daemon 侧的 `birdied stop`、`--json`、`--env-file` 在 `pkg/birdied`。依据：[M2 计划](../m2/01-plan.md) §5，W4；[02-lessons.md](../m2/02-lessons.md) §2、§3。

## 二进制

安装包把纯净版 `birdied` 放在资源目录（`resources/<os>-<arch>/bin/`，W11）。服务不直接运行那一份：应用会被移动、被自动更新整个替换。`Local.Install` 把它复制到桌面端的 `bin/`（Windows 上在 `%LOCALAPPDATA%`，§4.3），服务指向这个固定路径。Windows 上服务运行的是 `birdiedw.exe`（`-H windowsgui`，不弹控制台窗口，见 [daemon-server.md](daemon-server.md)）。

## 用户级服务

`Manager` 接口，每个平台一个实现，服务名是 bundle id 加 `.daemon`（D33）：

| 平台 | 实现 | 定义 |
| --- | --- | --- |
| macOS | `Launchd`：`~/Library/LaunchAgents/<名字>.plist`，`launchctl bootstrap/bootout/kickstart gui/<uid>` | `RunAtLoad`；`KeepAlive.SuccessfulExit=false`（只在异常退出时重启，`birdied stop` 之后不拉起）；`ThrottleInterval` 5 秒；**`ProcessType=Standard`**（`Background` 会被降速，magpie #2961）；标准输出写到 `bin/service.log` |
| Linux | `Systemd`：`$XDG_CONFIG_HOME/systemd/user/<名字>.service`，`systemctl --user` | `Restart=on-failure`、`RestartSec=5`；`WantedBy=default.target`，登录后启动，不启用 linger（登出后停） |
| Windows | `Schtasks`：任务计划 `\<名字>`，`schtasks /Create /XML`（UTF-16 加 BOM） | 触发器是当前用户登录（`UserId` 写明）；`InteractiveToken`、`LeastPrivilege`，不需要管理员；`ExecutionTimeLimit=PT0S`（默认 72 小时会结束 Daemon）；失败时每分钟重启，最多 3 次；电池供电照常运行 |

- **服务定义带版本标记**（`birdie-service-definition: N`，在 plist 的注释、unit 的注释、任务的描述里）。`Installed` 读出版本；比 `DefinitionVersion` 旧时调用方用 `Rewrite` 重写（magpie #2961 的教训：只改新写的定义，已装的没人管）。
- 定义文件 0600（plist、unit）：里面有出站代理，可能带用户名和密码。
- 参数：`serve --data-dir <Daemon 数据目录> --listen 127.0.0.1:<端口> --admin-listen 127.0.0.1:<端口> --log-file <数据目录>/logs/birdied.log`，可选 `--shutdown-timeout`。
- **出站代理**（§5.7）：launchd、systemd 写进定义的环境变量。任务计划不能给任务设环境变量，所以 Windows 上写进 `bin/birdied.env`（0600），`birdied serve --env-file` 在启动时读进环境。这个参数只认 `HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`（大小写两种），别的一律拒绝；Daemon 仍然只认环境变量（D13）。
- **Linux 上不能用 `systemctl --user` 时**（`Check`）区分三种原因，返回 `*ErrUnsupported`：没有 systemd（`no-systemd`）；WSL 没开 systemd（`wsl-without-systemd`，给出 `/etc/wsl.conf` 的改法）；会话没有用户总线（`no-user-bus`，经 `su`、`sudo` 进来的）。界面说明原因，M2 不支持在这些环境里安装本地 Daemon。

## 状态与操作（`Local`）

- **`Probe`**：服务装了没有、定义的版本（系统的记录）；在运行以控制 socket 能应答为准（`birdied version --json`），地址取它报告的。不解析服务管理器的状态文字：任务计划的随系统语言变。
- **`Install`**（§5.3 第 1–3 步）：从默认端口（正式版 3525/3526，dev 3535/3536）往上找两个都空闲的端口，两个一起挪，保持管理端口 = 推理端口 + 1；复制二进制；写定义；启动；等就绪（`WaitReady`：控制 socket 应答、`runtime.json` 是这个进程写的、管理端口 `/healthz` 200，默认最多 30 秒，超时返回 `*NotReadyError`，带日志末尾）。管理 header（第 4 步，`Birdied.EnsureAdminHeader`：有这台设备的组就 `rotate`，没有就 `add`）和实例登记（第 5 步）由调用方做。
- **`Start`**、**`Stop`**：停止一律 `birdied stop`，等退出完；没在运行不算错。
- **`Rewrite`**：stop、重写定义（新的端口或代理、版本过旧）、启动。
- **`UpdateAvailable`**：安装包里那份和 `bin/` 里那份的 SHA-256 不同（§5.5：本机构建的版本都是 `dev`，比不出新旧）。
- **`Upgrade`**（§5.5、D32）：先等 Daemon 空闲（调用方给一个查 `/concurrency` 的函数，`inFlight` 和 `queued` 都为 0，最多等 `idleWait`，超时返回 `ErrBusy`，界面让用户选“立即重启”或“稍后”；`force` 时不等）；`birdied stop`；现有的留作 `birdied.prev`；原子替换；启动。**新的起不来就回滚**：停掉、放回 `.prev`、启动，返回 `*RolledBackError`（带新版本的日志末尾；`Restarted` 为假表示旧版本也没起来，比如新版本改了数据格式，界面如实报告，不再重试）。
- **`Uninstall`**（§5.6 第 2、4 步）：stop、注销并删除服务定义、删除 `bin/` 下的二进制、`.prev` 和代理文件；`removeData` 为真时删除 Daemon 的数据目录（默认不删）。还原 Agent、吊销 key、删除钥匙串条目和桌面端的数据由调用方做（W10）。

## `proc`

桌面端运行的子进程一律经 `internal/desktop/proc`（参照 magpie `internal/proc` 的最小部分）：Windows 上的桌面端是 GUI 程序，它启动的控制台程序（`birdiedw.exe` 的子命令其实不需要，`schtasks.exe` 需要）会被分配一个新的控制台窗口，每次闪一下；没有控制台可以共享时带 `CREATE_NO_WINDOW`。`CommandContext` 在 context 结束 2 秒后关掉输出管道（magpie #123）。

## 测试

| 测试 | 内容 |
| --- | --- |
| `TestDefinitions` | 三种定义的内容（任何平台上都检查）：转义（XML、unit 的 `%` 和引号、Windows 命令行）、`ProcessType`、`SuccessfulExit`、环境变量、`ExecutionTimeLimit`、`UserId`、版本标记；UTF-16 加 BOM |
| `TestFreePortsAndTail` | 端口被占时往上找；日志末尾 |
| **`TestLocalLifecycle`** | **W4 的验收，真的装服务**：默认端口被占时另选；装上后 `Probe` 报告在运行、版本、地址；定义文件 0600；生成管理 header；打开一条 SSE，`Stop` 后它正常结束（不是被重置），等过 launchd 的重启间隔仍然没被拉起；`Start`；有进行中的请求时 `Upgrade` 先等、超时返回 `ErrBusy`，空闲后换成新版本；新版本起不来时回滚到上一份并重启；卸载（保留数据目录）后服务和二进制都没了，重装后管理 header 的组 id 不变、值换了（`rotate`）；结束时卸载并确认没有残余 |
| **`TestTwoServicesSideBySide`** | 两套服务（对应正式版和 dev 构建）同时运行，实例 id、地址不同；停掉一个另一个照常 |
| `pkg/birdied` 的 `TestApplyEnvFile` | `--env-file` 只设代理变量，BOM、注释、空行都认，`PATH` 被拒绝 |
| `internal/desktop/proc` | 输出、context 取消；Windows 上没有控制台时带 `CREATE_NO_WINDOW` |

装服务的两个测试只在 `BIRDIE_SERVICE_TESTS=1` 时运行（CI 的三个平台都设，本机默认跳过）；服务名带随机后缀，用真实的服务目录（systemd 只在固定目录里找 unit），数据目录和二进制在临时目录。

故意改坏：回滚时不放回 `.prev`，`TestLocalLifecycle` 报“旧版本也没起来”；plist 的 `KeepAlive` 改成总是重启，`birdied stop` 之后 launchd 把 Daemon 拉了起来，测试报“after stop: Running”。

没有做的：Windows 的非管理员账户和登录后没有窗口（CI 的 runner 是管理员，W12 实机）；`Probe` 之后各种状态的界面（设置页，W5）；首次运行向导里的安装（W9）。
