# 子系统：实例层

> 代码：`internal/desktop/instances`；调用 `birdied` 子命令的 `internal/desktop/daemonctl/cli.go`；测试用的 `internal/desktop/testdaemon`。依据：[M2 计划](../m2/01-plan.md) §4.3、§4.4，W3。

桌面端经实例层访问 Daemon：每个实例一个 `pkg/client` 加一条 SSE。M2 只有本地实例，数据结构支持多个（M3 加远端实例）。

## `instances.json`

在桌面端数据目录，0600，经 `internal/x/atomicfile` 写（留上一代 `.bak`）。读不出来（连 `.bak` 也坏了）或者格式版本比桌面端新时报错，不当作“没有实例”：那样下一次写入会清掉用户的实例列表。

| 字段 | 说明 |
| --- | --- |
| `id` | 桌面端本地生成（`in_` 加 12 位），和 Daemon 的 `instanceId` 无关；钥匙串的条目名用它 |
| `name`、`kind` | `kind` 是 `local` 或 `remote`；本地实例最多一个 |
| `adminURL` | 管理地址。本地实例每次连接都从 Daemon 的 `runtime.json` 重新读（换过端口），这里只是最后一次的值 |
| `header`、`device` | 管理 header 的名字和组名（本地实例默认是主机名） |
| `daemonId` | 最近一次连上时 Daemon 报告的 `instanceId` |
| `dataDir`、`service` | 本地实例的 Daemon 数据目录和服务名（W4） |

管理 header 的值不在这里。

## 管理 header 存在哪

`Secrets` 接口，条目名 `<实例 id>/admin-header`：

- **钥匙串**（`Keychain`）：MyGo 的 `Secrets`，service 显式指定为 bundle id（正式版 `io.github.jorben.birdie`，dev 构建 `….dev`），不随运行方式变。
- **文件兜底**（`FileSecrets`）：数据目录里一个 0600 的文件，值按十六进制存，经 `atomicfile` 写（`.bak` 和文件同一代，回退不会让旧值复活）。用在两种情况：Linux 上没有 Secret Service（MyGo 返回 `errors.ErrUnsupported`），以及 macOS 上的 dev 构建（每次重新编译读钥匙串都会被系统询问）。`OpenSecrets` 返回是否用了兜底，界面要标明“系统钥匙串不可用，管理 header 存在文件里”。

## 连接（`Conn`）

`Run` 一直保持连接，直到 context 结束：

1. 取地址（本地实例从 `runtime.json`）和管理 header；钥匙串里没有值，且能 rotate（本地实例）时，先生成一组。
2. `GET /api/v1/info`。`401` 且能 rotate 时 rotate 一次再试；还是不行就是 `unauthorized`。
3. **兼容性**：`apiVersion` 和桌面端要求的不一致就是 `incompatible`（M2 期间 `0.x`，必须完全一致，§4.4），带上实例的 `info`，页面只显示升级提示；不建客户端。
4. 打开 `GET /api/v1/events`：第一次连上，或者 Daemon 换了一个（`instanceId` 变了）时不带 `Last-Event-ID`，并向上层发一条 `resync`（拉取全部数据）；之后重连都带上收到的最后一个 id，Daemon 补发错过的事件，补不上时它自己发 `resync`。
5. 读事件，`ping` 不往上转发。**超过 `PingTimeout`（默认 45 秒，Daemon 每 15 秒 ping 一次）没有任何数据就当作断线**，关掉流重连。
6. 断开后状态变成 `offline`（保留上一次的 `info`，页面保留最后的数据），退避重连：0.5 秒起每次翻倍，最多 10 秒；连上过就从头来。

**本地实例的 rotate**：经控制 socket 执行 `birdied admin-header list`，有这台设备的组就 `rotate`，没有就 `add`（`daemonctl.Birdied.EnsureAdminHeader`，和安装时的第 4 步是同一个函数），新值存进钥匙串。`rotate` 不改组 id，这台设备签发的 key 仍然归它。远端实例（M3）没有这条路，只能报 `unauthorized`。

状态和事件在 `Conn` 自己的 goroutine 上回调（`OnState`、`OnEvent`），界面用 `mygo.RunOnMain` 转到主线程再 `Invalidate`（W1 测过这一段不到 1 毫秒）。

## `daemonctl.Birdied`

调用 `birdied` 可执行文件的运维子命令，解析 `--json` 输出（M2 §5.8）：`ClientVersion`、`ServerVersion`、`AdminHeaders`、`AddAdminHeader`、`RotateAdminHeader`、`EnsureAdminHeader`、`Stop`。经 `internal/desktop/proc` 运行（Windows 上不弹窗口）。退出码 2、3、4、5 对应 `ErrNotRunning`、`ErrPermission`、`ErrProtocolMismatch`、`ErrStillStopping`，可以 `errors.Is`。

## 测试

`internal/desktop/testdaemon` 编译当前代码的 `birdied`（每个测试进程一次），在短路径的临时数据目录里启动，读 `runtime.json`、等 `/healthz`；不 import `internal/daemon`（桌面端的依赖规则）。

| 测试 | 内容 |
| --- | --- |
| `TestStore` | 增删改、只能有一个本地实例、0600、读不出来和格式太新时报错 |
| `TestFileSecrets` | 读写删、0600、不明文存、坏 key |
| `TestConnRealDaemon` | **W3 的验收**：真实的 `birdied`；钥匙串里没有值时第一次连接就生成一组并在线，收到 `resync`；签发 key 后收到 `config.changed`；Daemon 用 `birdied stop` 停掉后 `offline`，在新端口上重启后自动恢复并再 `resync`；钥匙串的值被删后自动 rotate 并恢复，旧值失效；值还在但已经失效（另一处 rotate 了）时 401，自动 rotate 后恢复 |
| `TestConnIncompatible` | 要求的 `apiVersion` 不一致时 `incompatible`，带 `info`，没有客户端 |
| `TestConnUnauthorizedWithoutRotate` | 远端实例 401 时 `unauthorized` |
| `TestConnPingTimeout` | 超过 `PingTimeout` 没有数据时断线重连；重连带 `Last-Event-ID`，断线期间的事件被补发，不再 `resync` |

故意改坏：401 时不 rotate，`TestConnRealDaemon` 停在 `unauthorized`；重连不带 `Last-Event-ID`，`TestConnPingTimeout` 收不到断线期间的事件。
