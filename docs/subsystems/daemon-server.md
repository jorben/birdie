# 子系统：Daemon 进程、管理 API 与控制 socket

> 代码：`internal/daemon/{server,api,control,events,config}`、`pkg/{api,client,birdied}`。依据：[M1 计划](../m1/01-plan.md) §4.1、§4.5、§5.3–§5.4、§8。

## 启动顺序（`server.Run`）

1. 打开数据目录并加锁；读 `instance.json`、`secret.key`、两套凭证。任何一步失败都退出。
2. 依次监听控制 socket、推理端口、管理端口；任何一个失败都退出。
3. 写 `runtime.json`，打印监听地址、build、实例 id；一组管理 header 都没有时警告并提示 `birdied admin-header add`。
4. 三个 `http.Server` 开始服务。因为全部监听成功之后才开始服务，`/healthz` 能答话时所有状态都已加载。

退出（SIGINT / SIGTERM）：先关事件总线，结束所有 SSE；再对三个 server 调 `Shutdown`，等进行中的请求最多 `--shutdown-timeout`，超时后 `Close`；最后删 `runtime.json`、socket（`SetUnlinkOnClose`），释放锁。

## 三个监听

| | 路由 | 认证 |
| --- | --- | --- |
| 推理端口 | `GET /healthz`；四种协议的路由（[gateway.md](gateway.md)）；`/api/*` 一律 404；没有路由的路径先认证 API Key，无效 401、有效 404 | API Key（`/healthz` 免） |
| 管理端口 | `GET /healthz`；`/api/v1/*` | 管理 header（`/healthz` 免）。认证在路由之前，没有凭证的请求不会知道哪些路径存在 |
| 控制 socket | `/control/v1/version`、`/control/v1/admin-headers…` | 能连上就是授权（socket 0600，数据目录 0700） |

管理端口和控制 socket 用同一组 handler（`internal/daemon/api`），调用同一组 `auth.Auth` 方法，写入路径只有一条。控制 socket 只挂运维子命令用的几条。

## 管理 API（M1 W3 已实现的部分）

| 方法和路径 | 说明 |
| --- | --- |
| `GET /api/v1/info` | 带 `adminGroup`（这次请求所用的组 id 和组名） |
| `GET /api/v1/events` | SSE：`retry: 3000`；带 `Last-Event-ID` 补发，补不上发 `resync`；15 秒一次 `ping`；`X-Accel-Buffering: no` |
| `GET/POST /api/v1/admin-headers`、`POST …/{name}/rotate`、`DELETE …/{name}?revokeKeys=` | |
| `GET/POST /api/v1/keys`、`DELETE /api/v1/keys/{id}`、`DELETE /api/v1/keys?name=&keep=` | |

错误统一为 `{"error":{"code","message"}}`，错误码见 `pkg/api`。事件 id 从启动时刻的微秒数开始递增，所以带着上一次进程的 id 重连会收到 `resync`。

## 运维子命令

| 退出码 | 含义 |
| --- | --- |
| 0 | 成功 |
| 1 | Daemon 拒绝了操作（原样显示错误码和说明），或启动失败 |
| 2 | Daemon 没在运行：socket 不存在，或连接被拒绝（包括被强杀后留下的旧 socket；Windows 上的 `WSAECONNREFUSED` 单独识别） |
| 3 | 没有权限连 socket |
| 4 | 控制协议版本不一致 |
| 5 | `birdied stop`：等了 `--wait` 还没退出完（进行中的请求还没做完） |
| 64 | 参数错误（sysexits 的 `EX_USAGE`；2 已经被“没在运行”占用） |

`birdied version` 类似 `docker version`：Server 部分连不上时退出码按上表；`--client` 只输出本二进制的部分，桌面端查二进制版本时用它。

**机器可读的输出**（M2 §5.8）：`version`、`admin-header list/add/rotate/remove`、`plugins`、`stop` 都有 `--json`，桌面端解析它们，不靠人看的文字。`version --json` 是 `{"client": {...}, "server": {...}}`，连不上时没有 `server`，原因在 `serverError`，退出码照上表。

**`birdied stop`**（M2 §5.8，architecture.md §2.3）：经控制 socket 的 `POST /control/v1/stop` 请 Daemon 优雅退出，和 SIGTERM 是同一条路径（`server.Run` 的 context 被取消）：停止接受新连接，进行中的请求做完，最多 `--shutdown-timeout`，再清理 `runtime.json` 和 socket、释放锁。Daemon 先回 202（`{pid, instanceId}`）再开始退出；`birdied stop` 默认接着探测控制 socket，直到它不再应答（退出完成），最多 `--wait`（默认 2 分钟），超时退出码 5；`--no-wait` 收到 202 就返回。三个平台都用它：Windows 上没法给别的进程发 SIGTERM。

**Windows 上的两个可执行文件**（M2 §5.2）：`birdied.exe` 是普通的控制台程序，终端里运行子命令时 cmd、PowerShell 会等它结束。`birdiedw.exe` 是同一个 main 包以 `-ldflags "-H windowsgui"` 链接的 GUI 程序，任务计划在用户的登录会话里运行它时不弹常驻的控制台窗口；本地 Daemon 的服务指向它，桌面端经管道调用它的子命令也不受影响。计划原来的做法是只编一个 GUI 程序、启动时 `AttachConsole`：magpie 这样做过，结果 shell 不等 GUI 程序结束，提示符先回来、输出打在后面，输入被 shell 和程序一起读（magpie #3737），只好另加一个 `magpie.com` 启动器。两份二进制更简单，代价是安装包里多一个约 8 MB 的文件。

## 测试

- `internal/daemon/server`：进程内启动，`pkg/client` 走管理 API，控制 socket 生成第一组 header；两台设备的 key 互不影响；SSE 补发和 resync；优雅退出时进行中的流完整结束、SSE 立即结束、`runtime.json` 和 socket 被清理、锁被释放。
- `test/e2e`：编译真实的 `birdied`，用子命令和 `pkg/client` 走完整流程；SIGTERM（Unix）；`birdied stop` 时进行中的流完整结束（三个平台）、没在运行时退出码 2、`--no-wait`；`version`、`admin-header` 的 `--json`；`GET /keys` 的 `lastUsedAt`；`birdied.exe` 和 `birdiedw.exe` 的 PE 子系统（任何平台交叉编译后检查），Windows 上经管道读 `birdiedw` 的输出；Daemon 没在运行、被强杀后、没有权限（chmod 000 模拟另一个系统用户）时的退出码；第二个 Daemon 被拒绝。
