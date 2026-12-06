# M1 实施计划：Daemon

> 状态：已评审（2026-12-05），第二轮和第三轮（2026-12-06）评审的修正已合入，可以开工。
> 依据：[../architecture.md](../architecture.md)（决策编号 D1–D36 同该文 §0）、[../magpie/10-migration-notes.md](../magpie/10-migration-notes.md)（迁移清单）。本文只把 M1 细化到可以开工的程度，不改动架构结论；和架构文档冲突时以架构文档为准，并回头修正本文。
> 评审时确认的事项汇总在 §12。

## 1. 目标与范围

### 1.1 完成标准（architecture.md §8）

1. 手动配置 Agent 后能用：把网关地址和 API Key 写进 Claude Code、Codex 等 Agent 的配置，能正常对话，包括流式输出和工具调用。
2. 用 curl 加管理 header 能完成所有管理操作。
3. `birdie-build` 能编进 Codex 插件原型，并完成一次新授权和一次对话。
4. 桌面端技术验证（W14）有明确结论。

### 1.2 做什么

| 范围 | 内容 |
| --- | --- |
| 仓库 | 主 module、独立的 `pkg/plugin` module、`go.work`、CI、依赖规则测试 |
| 推理面 | Chat Completions、Responses（只做 HTTP）、Anthropic Messages（含 `count_tokens`）、Gemini（含 `countTokens`）、`/v1/models`；协议转换（含推理状态的往返）；候选、回退、冷却、亲和、并发；路由组和 `auto/<model>`；流式心跳 |
| 上游 | 只有 API Key 类 provider，加 13 个预设；模型目录 |
| 用量 | 账本和计价，汇总 API |
| 管理面 | `/api/v1/*` 全部资源、SSE 事件流 |
| 认证 | 多组管理 header；API Key（归属于签发它的设备，分两步清理同名旧 key） |
| 运维 | `birdied serve / admin-header / plugins / version` |
| 插件 | `pkg/plugin` v0、插件宿主、按模块路径确认、`pkg/birdied.Main()`、`birdie-build`；私有的 Codex 插件原型 |
| 桌面端技术验证 | MyGo + Onevra 原型（W14），和 Daemon 并行做。它不属于 Daemon，但结论决定 M2 能不能按 D5 开工 |

### 1.3 不做什么

| 不做 | 放到 |
| --- | --- |
| 桌面端（W14 的技术验证原型除外）、本地服务安装、`runtime.json` 以外的桌面集成 | M2 |
| `build/Dockerfile`、Docker 镜像、Caddy 部署文档 | M3 |
| Smart 策略按订阅额度排序、`Quoter` 的界面展示、插件的社区插件提示文案打磨 | M3 |
| Codex 插件的额度、完整错误映射和发布、`plugintest` 一致性测试套件 | M3（M1 只放一个最小的 `plugintest` 骨架） |
| Responses 的 WebSocket、`/v1/responses/compact` | 有需求再加 |
| 生图、语音、embeddings、Ollama 兼容接口、脱敏、限额 | 后置（迁移清单 §3.3） |

## 2. 工程约定

| 项 | 约定 |
| --- | --- |
| module 路径 | `github.com/jorben/birdie`（§12 第 1 条）；插件接口是 `github.com/jorben/birdie/pkg/plugin` |
| 桌面端 bundle id | 正式版 `io.github.jorben.birdie`，本地 dev 构建 `io.github.jorben.birdie.dev`（D33），dev 构建用独立的本地 Daemon（architecture.md §6.1）。M1 不做桌面端，M2 打包时使用；对 M1 的要求只有一条：`--data-dir`、`--listen`、`--admin-listen` 足以让两套 Daemon 在同一台机器上共存，不引入 dev 模式 |
| Go 版本 | 主 module `go 1.27.3`（MyGo 的要求，D5）；`pkg/plugin` 声明 `go 1.25`，不让插件仓库跟着抬高要求 |
| cgo | Daemon 和 `pkg/plugin` 一律 `CGO_ENABLED=0`（D30），CI 用这个设置交叉编译 |
| 日志 | `log/slog`，默认输出到 stderr，由 systemd 或 Docker 收集。带 `--log-file` 时改写到文件，并自己按大小轮转：launchd 不轮转，Windows 任务计划不收集 stderr，本地服务（M2）要靠它（§4.1） |
| 第三方依赖 | 尽量少。M1 已知需要：`github.com/klauspost/compress`（解 zstd 请求体，§7.3）。`fsnotify`、`yaml.v3` 到 M2 随 `filememo`、`pkg/edit` 引入。HTTP 路由用标准库 `net/http` 的模式匹配，不引入框架 |
| 许可 | 移植的 magpie 代码保留原版权声明；仓库根目录加 `THIRD_PARTY_NOTICES`（迁移清单 §10） |
| 提交 | 沿用现有格式 `type(scope): emoji Subject` |
| 设计文档 | 每个子系统一份设计文档，放在 `docs/subsystems/`，行为变化在同一个 PR 里更新 |

动手前通读 magpie 的 `LESSONS.md`（约 100 KB），尤其是 Windows rename、读失败当作空、流式回退这几类。

## 3. 仓库骨架

按 architecture.md §7 建立，M1 只建 Daemon 用到的部分：

```
birdie/
├── go.mod                    # github.com/jorben/birdie
├── go.work                   # use . ./pkg/plugin
├── cmd/
│   ├── birdied/main.go       # func main() { birdied.Main() }
│   └── birdie-build/
├── internal/
│   ├── x/                    # 共享小工具（迁移清单 §3.1）
│   │   ├── steady/ lastgood/ filelock/ lazyre/ stall/ beat/ testenv/   # filememo 到 M2 随 pkg/edit 移植
│   │   └── atomicfile/       # 新写：临时文件 + fsync + rename + .bak 的统一入口
│   ├── daemon/
│   │   ├── config/           # 参数、环境变量
│   │   ├── store/            # 数据目录、各状态文件的读写
│   │   ├── auth/             # 管理 header、API Key
│   │   ├── catalog/          # 模型目录
│   │   ├── provider/         # provider、预设、模型列表
│   │   ├── group/            # 路由组
│   │   ├── gateway/          # 推理面：IR、协议、路由、回退
│   │   │   └── routes/       # 路由策略
│   │   ├── usage/            # 用量账本
│   │   ├── account/          # 插件宿主、订阅账号、凭证
│   │   ├── control/          # 本机控制 socket：运维子命令经它交给运行中的 Daemon（§5.4）
│   │   ├── events/           # 进程内事件总线，供 SSE 使用
│   │   ├── api/              # 管理面 handler
│   │   └── server/           # 两个 http.Server 的装配和生命周期
│   └── deptest/              # 依赖规则测试
├── pkg/
│   ├── birdied/              # Main()、运维子命令
│   ├── api/                  # 管理 API 契约（Go 类型）
│   ├── client/               # 管理 API 的 Go 客户端（M1 给 e2e 测试用，M2 给桌面端用）
│   └── plugin/               # 独立 module
│       ├── go.mod
│       ├── decl/
│       └── plugintest/
├── test/e2e/                 # 端到端测试：真实启动 birdied + 假的上游
└── docs/
```

**依赖规则测试**（`internal/deptest`，用 `go list -deps -json` 实现）：骨架阶段就写好，目录还是空的时候也要能跑通。

| 规则 | 检查方式 |
| --- | --- |
| `internal/daemon` 不 import `internal/desktop` | 遍历 `./internal/daemon/...` 的依赖 |
| `internal/x` 不 import `internal/daemon`、`internal/desktop` | 同上 |
| `pkg/plugin` 不依赖主 module | 在 `pkg/plugin` 目录里 `go list -deps`，结果里不能出现主 module 路径 |
| `pkg/api` 只依赖标准库和 `pkg/plugin/decl` | 契约包保持干净，桌面端以后直接用 |
| `birdied` 不含 MyGo 和 Onevra | `go list -deps ./cmd/birdied` 里没有这两个模块的路径 |
| 主 module 不 import 任何插件 | 依赖里只允许出现主 module、`pkg/plugin` 和白名单里的第三方模块 |

**CI**（GitHub Actions）：

- `go vet`、`go test -race ./...`（Linux、macOS、Windows 三个平台都跑，`steady` 和 `lastgood` 的测试必须在 Windows 上跑）；
- `CGO_ENABLED=0` 交叉编译 `birdied`：linux、darwin、windows × amd64、arm64；
- `pkg/plugin` 单独 `go test`，不经过 `go.work`（`GOWORK=off`），确认它真的独立；
- e2e 测试（§10）。

## 4. 配置与数据目录

### 4.1 启动参数

优先级：命令行参数 > 环境变量 > 默认值。

| 参数 | 环境变量 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `--listen` | `BIRDIE_LISTEN` | `127.0.0.1:3525` | 推理面（D14、D15） |
| `--admin-listen` | `BIRDIE_ADMIN_LISTEN` | `127.0.0.1:3526` | 管理面 |
| `--data-dir` | `BIRDIE_DATA_DIR` | macOS / Linux：`$XDG_CONFIG_HOME/birdie`，未设置时 `~/.config/birdie`；Windows：`%APPDATA%\birdie` | |
| `--cache-dir` | `BIRDIE_CACHE_DIR` | `<data-dir>/cache` | 模型目录缓存等可以重新下载的文件 |
| `--control-socket` | `BIRDIE_CONTROL_SOCKET` | `<data-dir>/birdied.sock` | 本机控制 socket（§5.4）。Unix socket 路径有长度上限（macOS 104 字节、Linux 108 字节），自定义的 `--data-dir` 很长时用它换一个短路径；超长时启动报错并给出提示。数据目录所在的文件系统不支持 Unix socket 时也用它挪到本地路径（§4.3） |
| `--public-url` | `BIRDIE_PUBLIC_URL` | 空，此时 `inferenceURL` 返回监听地址；监听的是通配地址（`0.0.0.0`、`[::]`）时为空 | architecture.md §4.1 |
| `--first-byte-timeout` | `BIRDIE_FIRST_BYTE_TIMEOUT` | `55s` | 流式请求开始输出前的上限（§7.6），`0` 表示不限；`PUT /settings` 设置过之后以设置为准 |
| `--catalog-url` | `BIRDIE_CATALOG_URL` | `https://models.dev/api.json` | 模型目录的地址，可以换成镜像；`off` 表示不联网更新，只用缓存和兜底快照（§6.3） |
| `--admin-header` | `BIRDIE_ADMIN_HEADER` | 空 | 一组 `Name: value`，明文不落盘（§4.3） |
| — | `BIRDIE_TRUSTED_PLUGINS` | 空 | `module@version ...`，版本可写 `*`（D26） |
| `--log-level` | `BIRDIE_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| `--log-file` | `BIRDIE_LOG_FILE` | 空，只写 stderr | 设置后日志改写到这个文件，按大小轮转（10 MB 一份，保留 3 份），轮转自己实现，不引入依赖。桌面端安装本地服务时会带上它（architecture.md §6.1） |
| `--shutdown-timeout` | `BIRDIE_SHUTDOWN_TIMEOUT` | `30s` | 收到退出信号后等进行中请求的上限（§4.5） |
| — | `HTTPS_PROXY`、`HTTP_PROXY`、`ALL_PROXY`、`NO_PROXY` | — | 出站代理（D13）；前两个都没有时读 `ALL_PROXY`。provider 可以单独指定代理，优先于这里（§6.1） |

`--cache-dir` 默认放在数据目录下，而不是系统缓存目录：Docker 只挂一个 `/data` 卷就够了，本地也少一个要清理的位置。

### 4.2 数据目录布局

```
<data-dir>/
├── daemon.lock           # filelock：同一数据目录只能有一个 Daemon（§4.3）
├── birdied.sock          # 0600，本机控制 socket，Daemon 运行时存在（§5.4）；可以用 --control-socket 挪走
├── runtime.json          # 每次启动写入：实际监听地址、pid、版本、启动时间
├── instance.json         # instanceId（第一次启动时生成，之后不变）、创建时间
├── secret.key            # 0600，32 字节随机数，用来加密凭证字段（§4.4）
├── admin-headers         # 0600，多组管理 header，只存哈希
├── keys.json             # 0600，推理面 API Key，只存哈希
├── providers.json        # 0600，provider 和它们的 key（key 字段加密）
├── groups.json           # 路由组
├── plugins.json          # 被关掉的插件和确认记录
├── accounts.json         # 0600，订阅账号（凭证字段加密）
├── settings.json         # 实例级设置（少量）
├── state/
│   ├── rests.json        # 冷却状态
│   └── affinity.json     # 亲和记录
├── usage/
│   └── 2026-12.jsonl     # 用量账本，按月分文件
├── logs/                 # 只在 --log-file 指到这里时存在（桌面端安装的本地服务）
├── plugins/<id>/         # Host.DataDir()：每个插件自己的目录
└── cache/
    └── catalog/          # models.dev 目录缓存
```

所有文件都由 Daemon 创建，目录权限 0700。

### 4.3 写入规则

都经过 `internal/x/atomicfile`，不在各个包里各写一套：

- 写：临时文件 → fsync → rename，替换前把旧文件留作 `.bak`；Windows 上用 `steady` 处理 rename 竞态。
- 读：文件不存在才当作空；存在但读不出、解析失败时返回错误，接着尝试 `lastgood` 保存的上一份好的版本，都不行就拒绝启动并说明是哪个文件。**绝不把读失败当成空**，否则下一次写入会把数据清掉。
- 每个 JSON 文件顶层带 `"version": 1`，以后改格式时按版本迁移。
- **单一写入者（D34）**：只有 Daemon 写数据目录。
  - `daemon.lock` 保证同一个数据目录只有一个 Daemon：Daemon 运行期间一直持有它。锁用操作系统的文件锁（flock / LockFileEx），进程退出时由系统释放，不会留下失效的锁。
  - 运维子命令不碰锁，也不读写数据文件，只经控制 socket 请 Daemon 执行；Daemon 没在运行或没有权限时直接报错（§5.4）。
  - 所以 Daemon 不需要监视文件变化，改动立即生效。进程内每个文件再各有一把锁。
- Daemon 运行期间，数据目录里的文件归它所有，不支持手工编辑（会被下一次写入覆盖）。
- `keys.json` 和 `admin-headers` 多一条规则：每次写入成功后立即更新 `lastgood` 副本，读失败时只回退到这份副本，不用 `.bak`。`.bak` 比当前落后一个版本，回退到它会让刚吊销的 key 或管理 header 重新生效。发生回退时日志里明确警告，提示检查最近的吊销是否还在。
- 数据目录要放在本地文件系统上：网络共享（SMB、NFS）和部分容器挂载方式上，文件锁和 Unix socket 不一定可靠（没有实测）。控制 socket 可以用 `--control-socket` 单独挪到本地路径，官方 Docker 镜像默认就这样做（architecture.md §2.4）。
- `state/` 下的运行状态允许丢失：读失败时记日志、当作空，不阻止启动。这是唯一的例外。
- `usage/*.jsonl` 只追加，每行一条记录；启动时如果最后一行不完整（写到一半断电）就截掉。

### 4.4 文件格式要点

只列关键字段，完整定义以 `internal/daemon/store` 的 Go 类型为准。

**`runtime.json`**

```json
{"version":1,"pid":4242,"birdieVersion":"0.1.0","apiVersion":"0.1",
 "listen":"127.0.0.1:3525","adminListen":"127.0.0.1:3526","startedAt":"2026-12-05T10:00:00Z"}
```

监听地址写实际绑定的地址（参数里写 `:0` 时是系统分配的端口），e2e 测试也靠它找端口。

**`admin-headers`**：每行一组，字段用制表符分隔，`#` 开头是注释。

```
# id	name	header	sha256	createdAt
ah_7k3q9v2m	laptop	X-Birdie-Admin-Key	sha256:9f86d0…	2026-12-05T10:00:00Z
```

组 id 是 `ah_` 加随机字符，`add` 时生成，`rotate` 时不变，组删掉后也不再分配，API Key 的 `owner` 记的就是它（§5.2）。组名用于命令行和界面，可以在删掉后重新使用。

值是 32 字节随机数的 base64url，熵足够，所以直接用 SHA-256，不用慢哈希。

**`keys.json`**：`id`、`owner`（签发它的那组管理 header 的组 id，即设备，§5.2）、`name`（如 `claude-code`；界面和日志里显示为 `<组名>/<name>`，如 `laptop/claude-code`，组名按 `owner` 现查）、`prefix`（明文前 8 位，用于界面和日志）、`hash`、`models`（允许的模型，空表示全部）、`createdAt`。key 的格式是 `bk-` 加 43 个 base64url 字符。

**`providers.json`**：见 §6.1。

**`usage/*.jsonl`**：每次向上游发出的尝试写一行，同一请求的多次尝试共用 `routeId`；失败的尝试也记（token 一般是 0），便于排查回退。字段：

| 字段 | 说明 |
| --- | --- |
| `t`、`routeId` | 时间；同一请求的标识 |
| `callerKeyId`、`callerKeyName` | 调用方的 API Key |
| `protocol`、`upstreamProtocol`、`stream` | 客户端协议、上游协议、是否流式 |
| `provider`、`providerKeyId`、`account` | 回答的 provider；所用 provider key 的指纹（不是原文）；插件账号的显示名 |
| `requested`、`model`、`served` | 客户端请求的模型名（可能是 `group/…`、`auto/…`）；发给上游的模型 id；上游回复里自报的模型 |
| `in`、`out`、`cacheRead`、`cacheWrite`、`reasoning` | 各类 token |
| `cost` | 美元，写入时按目录价格 × `priceRate` 算好存下，之后改价格不影响历史；价格未知时不写这个字段，汇总时算作“未计价” |
| `latencyMs`、`ttftMs` | 总耗时、首个 token 的耗时 |
| `status` | HTTP 状态码，或错误码 |
| `probe` | 测试连接等探测请求，不计入花费（§6.4） |

**汇总不扫文件**：Daemon 启动后在后台读一遍保留期内的账本，在内存里按“15 分钟（UTC）× 模型 × provider × key”建立聚合，之后每写一条记录就增量更新。`/usage/summary` 只读这份聚合，建好之前返回 `503 usage_indexing`；只有明细接口 `/usage/records` 读文件。桶取 15 分钟，是因为有的时区相对 UTC 偏移半小时或 45 分钟，按 `tz` 划分一天时桶的边界仍然对得上。

**凭证加密**：provider 的 key 和订阅账号的凭证都以 `enc:v1:<base64>` 的形式存储，用 `secret.key` 做 AES-256-GCM。和 architecture.md §5.6 说的一样，这层加密只防备份、同步盘、误传时文件单独泄露，不是访问控制。provider 的 key 和订阅凭证用同一套机制加密（§12 第 2 条）。

`secret.key` 出问题时，既不丢数据，也不把所有者锁在外面：

- 文件存在但读不出：和其他状态文件一样，拒绝启动并说明原因（§4.3）。
- 文件不在了但已经有密文（例如恢复备份时漏了它），或者某个字段解不开：Daemon 照常启动，否则连管理面都进不去。文件不在时生成新的 `secret.key`；解不开的 provider key 标为 `undecryptable`，需要重新填写，订阅账号变成 `needs-reauth`。原来的密文原样保留，用户重新填写或重新授权时才覆盖；启动日志和对应的管理 API 响应里标出来。

**`plugins.json`**：`disabled`（被关掉的插件 id 列表；编进来的插件默认启用，不在列表里的都是启用，§9.2）；`confirmed`：每个 id 一条，记录确认时的模块路径、版本、确认方式（`desktop` / `cli`）和时间（D26）。`BIRDIE_TRUSTED_PLUGINS` 只在内存里生效，不写进这个文件。

### 4.5 启动与退出

**启动**：

1. 拿 `daemon.lock`；拿不到就立即退出，说明同一数据目录已经有 Daemon 在运行。
2. 读取各状态文件（§4.3）；第一次启动时生成 `instance.json` 和 `secret.key`。
3. 监听推理端口、管理端口和控制 socket，任何一个失败就退出。
4. 写 `runtime.json`，日志里打印监听地址、`build`、插件列表和确认状态。

**退出**（SIGTERM / SIGINT）：

1. 推理端口和管理端口停止接受新连接；
2. 等进行中的请求结束，最多等 `--shutdown-timeout`（默认 30 秒），超时后中断剩下的流；
3. 写完用量记录和 `state/`，删掉 `birdied.sock` 和 `runtime.json`，释放锁。

桌面端升级本地 Daemon 时会先经 `/api/v1/concurrency` 等到空闲再发退出信号（D32），所以 30 秒的上限一般用不上。异常退出留下的 `runtime.json` 和 socket 文件在下次启动时覆盖；桌面端和运维子命令连不上时按“没在运行”处理。Windows 的任务计划停止任务时不发信号，M2 的 `daemonctl` 需要另一种退出方式（例如经控制 socket 请求退出），届时确定。

## 5. 认证

### 5.1 管理 header（D17）

- 来源：`admin-headers` 文件里的各组，加上 `--admin-header` / `BIRDIE_ADMIN_HEADER` 的一组（组名和组 id 都固定为 `env`，`admin-header add` 不能使用这个名字）。
- 校验：遍历各组，header 名不区分大小写，值的哈希做常量时间比较，任意一组匹配即通过。不匹配一律 `401`，响应不说明原因。
- 一组都没有时：管理面一律 `401`，启动日志提示运行 `birdied admin-header add <设备名>`。
- 请求上下文里记下是哪一组通过的（组 id 和组名）：组 id 用作签发 key 的 `owner`（§5.2），组名用于日志和“当前设备”的显示。
- 日志、错误信息里只出现组名，不出现 header 的值（D16）。

### 5.2 API Key（D18）

- 读取位置，按顺序：`Authorization: Bearer`、`x-api-key`、`x-goog-api-key`、查询参数 `key`。
- 校验通过后，请求上下文里带上 key 的 id 和名字，用于用量记录和模型限制。
- 归属：签发时 Daemon 把这次请求所用管理 header 的组 id 记为 key 的 `owner`（§5.1、§4.4），不接受客户端自报。组 id 在实例内唯一且永不复用，所以它就是设备标识；不用组名，是因为组删掉后可以再建同名的组，新的一组不应该接管旧设备的 key。`rotate` 不改组 id，key 的归属不受影响。按名字清理旧 key（§8.2）只在同一个 `owner` 内进行，两台设备不会互相吊销对方的 key（architecture.md §4.3）。
- 模型限制：按解析后的规范名检查（§7.2），不在 key 的 `models` 里时返回 `403`，错误形状按请求的协议。
- 本地实例也要 key，没有 loopback 例外。
- 日志和请求记录里去掉查询参数 `key`。

### 5.3 运维子命令

| 命令 | 行为 |
| --- | --- |
| `birdied admin-header list` | 列出组 id、组名、header 名、创建时间，不显示值 |
| `birdied admin-header add <name> [--header <Name>]` | 生成一组，明文只输出到 stdout 这一次；同名已存在时报错 |
| `birdied admin-header rotate <name>` | 只换这一组的值，旧值立即失效；组 id 不变，这台设备签发的 key 照常可用。设备只是丢了值（桌面端重装、钥匙串被清掉）时用它，不要 `remove` 再 `add`：那样得到新的组 id，旧 key 清理不到 |
| `birdied admin-header remove <name> [--revoke-keys]` | 删掉这一组；带 `--revoke-keys` 时先吊销 `owner` 是这一组的所有 API Key，再删这一组，并列出被吊销的 key（architecture.md §4.3）。默认不带，key 保留 |
| `birdied plugins list` | 列出编进来的插件：id、模块路径、版本、校验和、确认状态 |
| `birdied plugins confirm <module>@<version>` | 确认插件（D26）；模块或版本和二进制里的不一致时报错 |
| `birdied version` | 先输出本二进制自己的版本、`apiVersion`、`build`（`official` / `custom`）和插件列表（读自身 BuildInfo，不需要 Daemon）；再输出正在运行的 Daemon 的版本，连不上时这一部分显示错误原因（类似 `docker version` 的 Client / Server 两段）。加 `--client` 时只输出本二进制的部分，不连 Daemon，退出码 0；不加时 Server 部分连不上，退出码按下面 §5.4 的表 |

这些命令都带 `--data-dir` 和 `--control-socket`，用来找到控制 socket。除了 `version` 的本地部分，全部要求 Daemon 正在运行（§5.4）。`add`、`rotate` 的输出格式固定为一行 `Name: value`，方便桌面端（M2）和脚本解析；加 `--json` 时输出 JSON。

### 5.4 本机控制 socket（D34）

运维子命令是客户端，做法类似 docker CLI 和 `docker.sock`：只经控制 socket 请 Daemon 执行，自己从不读写数据文件。这样 Daemon 是数据目录唯一的写入者（§4.3）。

**为什么不走管理 API**：第一组管理 header 还不存在时（新部署、桌面端安装本地服务）管理 API 没法认证；运维子命令手里也不应该需要一组管理 header。

**做法**：

- Daemon 启动时在 `<data-dir>/birdied.sock` 监听 Unix domain socket，权限 0600，数据目录 0700。能连上它的只有同一系统用户和 root，这些人本来就能读写整个数据目录（包括 `secret.key`），所以**能连上就是授权**，不再要求管理 header。
- Windows 10 1803 起支持 AF_UNIX，Go 的 `net` 包可以直接用；socket 文件继承 `%APPDATA%` 的用户私有权限。Windows 上的行为在 W3 的 CI 里验证，不行再换命名管道，只影响 `internal/daemon/control`。
- socket 上跑 HTTP，路径前缀 `/control/v1`，只提供运维子命令要用的几条：管理 header 的列出、新增、轮换、删除，插件的列出、确认，版本信息。这些和管理 API 调用同一组内部函数，写入路径只有一条。其他管理操作不在 socket 上开放。
- 经 socket 的操作在日志里记为来自 `local`。

**子命令的流程**：连控制 socket → 请 Daemon 执行 → 输出结果。不重试，不回退到改文件。连不上时按原因报错并以非 0 退出：

| 情况 | 判断依据 | 错误信息要点 | 退出码 |
| --- | --- | --- | --- |
| Daemon 没在运行 | socket 文件不存在，或连接被拒绝（异常退出留下的旧 socket） | 说明尝试的 socket 路径；提示先启动 Daemon（`birdied serve`、系统服务或容器），以及 `--data-dir` / `--control-socket` 是否指对了 | 2 |
| 没有权限 | 连接或打开时得到 permission denied | 说明 socket 路径；提示用运行 Daemon 的同一系统用户执行（容器里用 `docker compose exec`） | 3 |
| 版本不兼容 | Daemon 返回的控制协议版本和子命令不一致 | 分别列出子命令和 Daemon 的版本，提示用和 Daemon 同版本的 `birdied` 执行 | 4 |
| Daemon 拒绝操作 | 例如同名 header 已存在、确认的模块和运行中的不一致 | 原样显示 Daemon 返回的错误码和说明 | 1 |
| 参数错误 | 子命令或参数不对 | 用法说明 | 64（sysexits 的 `EX_USAGE`；2 已经被“没在运行”占用） |

第一组管理 header 也这样生成：Daemon 在一组 header 都没有时照常启动（管理面一律 `401`），控制 socket 不需要管理 header，所以启动后就能执行 `birdied admin-header add`。桌面端安装本地服务时的顺序因此是：启动服务 → 等控制 socket 就绪 → `admin-header add` → 把明文存进钥匙串（architecture.md §6.1）。

Docker 部署时 `docker compose exec birdied birdied admin-header add laptop` 在同一个容器里执行，流程一样。镜像用环境变量指定数据目录（`BIRDIE_DATA_DIR=/data`）和控制 socket（`BIRDIE_CONTROL_SOCKET=/run/birdied/birdied.sock`，在容器内，不在挂载卷上），`exec` 进来的子命令读到同样的值（architecture.md §2.4）。所以这两项必须能用环境变量设置，不能只靠 `serve` 的命令行参数。

## 6. 上游：provider、预设、模型目录

### 6.1 Provider 结构

从 magpie 的 100 多个字段精简到下面这些（迁移清单 §3.2）：

| 字段 | 说明 |
| --- | --- |
| `id` | 模型名的前缀，`[a-z0-9-]{1,32}`；不能是保留字 `group`、`auto`，也不能和编进来的插件 id 相同（两者共用一个命名空间，§12 第 5 条）。创建或改名时冲突返回 `409 id_conflict`；如果是后来编进来的插件和已有 provider 冲突，见 §9.2 |
| `name` | 显示名 |
| `preset` | 来自哪个预设，可以为空 |
| `endpoints` | 每种协议一个 base URL：`chat`、`responses`、`anthropic`、`gemini`，至少一个 |
| `keys` | 多个 key：`id`、`name`、`secret`（加密）、`enabled`。本地模型（Ollama、LM Studio）可以没有 key |
| `models` | 模型列表：从厂商 `/models` 发现的，加上用户手动添加的；每个模型可以禁用。模型 id 按厂商原样保存，可以带 `/` 或 `:`（如 OpenRouter 的 `anthropic/claude-…`、Ollama 的 `qwen3:8b`）。不在列表里的模型仍然可以按 `<provider>/<model>` 请求（§7.2），只是没有元数据 |
| `routing` | key 之间的顺序策略：`order`（默认）/ `rotate` / `smart` |
| `maxConcurrency`、`queueLimit`、`queueWait` | 每个 key 的并发和排队上限 |
| `headers`、`extraBody` | 每个请求额外带的 header 和请求体字段 |
| `proxy` | 这个 provider 的出站代理：空表示跟随环境变量（§4.1）；`direct` 表示不走任何代理；或者一个代理地址（`http://`、`https://`、`socks5://`）。国内和海外厂商混用时，只靠全局的 `HTTPS_PROXY` 加 `NO_PROXY` 很难配。地址里的密码按凭证处理：加密存储，响应里不返回（参照 magpie `Provider.Proxy`） |
| `priceRate` | 价格倍率，默认 1 |
| `enabled` | 整个 provider 的开关 |
| `revision` | 每次修改加一，用于并发修改检测（§8.1） |

不读环境变量里的 key（沿用 magpie 的原则）。

### 6.2 预设

13 个：Anthropic、OpenAI、Gemini、DeepSeek、Kimi、智谱、MiniMax、火山方舟、百炼、OpenRouter、Ollama、LM Studio、自定义兼容端点。每个预设给出各协议的端点、默认的模型发现方式、文档链接。区域（如国内站和国际站）作为同一预设的选项。端点地址从 magpie `presets.go` 核对，不凭记忆写。

### 6.3 模型列表与目录

- provider 的模型优先来自厂商的 `/models`；创建、修改 provider 时拉一次，之后每 6 小时刷新，也可以用管理 API 手动刷新。
- `catalog` 提供上下文窗口、价格、推理档位、模态等元数据：启动时读缓存，后台每天更新一次 models.dev；都没有时用内置的兜底列表。下载走 `stall` 停滞检测。
- `GET /api/v1/models` 返回这个实例所有可选的模型：provider 模型、路由组、`auto/<model>`、插件账号的模型，每个都带元数据。桌面端的模型选择器（M2）和 Codex 模型目录（`codexcat`）都用它。

### 6.4 “测试连接”

`POST /api/v1/providers/{id}/test`：对指定 key 发一个最小请求（优先 `/models`，不支持时发一条最短的对话请求），返回耗时和错误原文。探测请求在用量里标记为 `probe`，不计费。

## 7. 推理面（gateway）

### 7.1 路由

| 方法和路径 | 协议 |
| --- | --- |
| `POST /v1/chat/completions` | OpenAI Chat |
| `POST /v1/responses` | OpenAI Responses（不支持 WebSocket） |
| `POST /v1/messages` | Anthropic Messages |
| `POST /v1/messages/count_tokens` | Anthropic token 计数 |
| `POST /v1beta/models/{call...}` | Gemini：`{call...}` 是 `<模型名>:generateContent`、`<模型名>:streamGenerateContent` 或 `<模型名>:countTokens`，由 handler 从末尾拆开 |
| `GET /v1/models`、`/v1/models/{id...}` | OpenAI 形状的模型列表；带 `anthropic-version` 头时返回 Anthropic 形状 |
| `GET /v1beta/models` | Gemini 形状的模型列表 |
| `GET /healthz` | 免认证，返回 `{"instanceId":"…","plane":"inference"}`（D36）。管理端口上也有，`plane` 是 `admin` |

和 magpie 一样，以上路径同时接受不带 `/v1` 的写法（部分客户端把 base URL 写成不带版本号的形式）。`/api/*` 在推理端口上一律 `404`。

Go 标准库的路由通配符必须占满整个路径段，`{model}:generateContent` 这种写法注册不了；模型名又带 `/`，一个路径段也装不下。所以凡是路径里带模型名的路由都用 `{name...}` 接住剩下的整段路径，再由 handler 自己拆（参照 magpie 的 `POST /v1beta/models/{call...}`）。

推理面的 `/v1/models` 只列出调用方 key 允许使用的模型（§5.2）。

### 7.2 模型名

| 写法 | 含义 |
| --- | --- |
| `<provider>/<model>` | 某个 provider 的模型，例如 `deepseek/deepseek-v4-pro` |
| `<plugin-id>/<model>` | 插件账号的模型，例如 `codex/gpt-5.5`；同一插件的多个账号是同一 provider 下的多个候选 |
| `group/<id>` | 路由组 |
| `auto/<model>` | 自动发现组：两个以上 provider 都有的同一模型 |
| 以上任一 + `:<effort>` | 推理档位后缀：`none` / `low` / `medium` / `high`（`off` 等同 `none`） |

**解析顺序**（推理档位后缀按下面的拆分规则处理）：

1. 和模型列表里的某一项完全相同（上表前四种写法）：就是它。
2. 第一个 `/` 之前是某个 provider 或插件的 id：交给它，`/` 之后的部分原样作为模型 id 发给上游，即使它不在这个 provider 的模型列表里。厂商的 `/models` 不全、刚出了新模型、端点根本没有 `/models` 时，不用等列表更新就能用；模型存不存在由上游回答。没有目录元数据的模型，用量记为未计价。用户在列表里手动禁用的模型除外，仍然返回 `404`。
3. 不带已知前缀的裸模型名（Agent 自己发出的后台请求常常这样，例如 Claude Code 的 haiku 档位）：在所有启用的 provider 和插件账号的模型列表里，按模型 id 找完全相同的。只有一个提供它，就路由过去；两个以上提供它，等同 `auto/<model>`。
4. 都不是：返回 `404 model_not_found`，错误形状按请求的协议。

用量记录的 `requested` 保留客户端原样发来的名字；API Key 的模型限制按解析后的规范名检查（§5.2）；`/v1/models` 只列规范名，不列裸名。参照 magpie `provider/models.go` 的 `resolveIn`。

**拆分规则**：

- provider 前缀按**第一个** `/` 拆：`openrouter/anthropic/claude-…` 是 provider `openrouter` 的模型 `anthropic/claude-…`。
- 推理档位后缀：只有最后一个 `:` 后面恰好是 `none`、`low`、`medium`、`high`、`off` 之一时，才当作档位；其他情况下 `:` 属于模型名，例如 Ollama 的 `ollama/qwen3:8b`。如果某个模型的 id 本身就以 `:low` 这类结尾，模型列表里的完全匹配优先。
- Gemini 路径里的 `:generateContent` / `:streamGenerateContent` / `:countTokens` 先拆掉，再按上面两条解析。

### 7.3 请求主链路

```
读请求体（限长，解 gzip / zstd）
 → API Key 认证、模型限制
 → 解析模型名：provider / 插件 / group / auto / effort
 → 规划候选：每个可用的 key 或账号一个候选；冷却中的排到最后
 → 路由策略排序（order / rotate / smart）、亲和优先
 → 并发和排队（每个 key 的上限）
 → 依次尝试候选：
     同协议：原样转发，只规整少数字段
     不同协议：parse → IR → render，流式逐事件转换
     还没向客户端写出内容时失败：记冷却，换下一个候选
     已经开始输出后失败：按协议的错误事件结束流
 → 记用量、路由 trace，推 SSE 事件
```

### 7.4 移植步骤

协议转换和路由是 M1 最大的工作量（magpie 参考范围约 2.9 万行）。按下面的顺序推进，每一步都能单独验收；**厂商怪癖补丁一律不预先带，遇到具体问题再加，并配上测试**。

| 步骤 | 内容 | 验收 |
| --- | --- | --- |
| G1 透传 | 单 provider、单 key；四种协议同协议原样转发（含流式）；`/v1/models`；`count_tokens` 原样转发到 Anthropic 协议的上游（用真实 Claude Code 验收时它就会调用） | 用 curl 和真实的 Claude Code（指向 Anthropic 协议的 provider）完成一次带工具调用的对话 |
| G2 IR 与 Chat ↔ Anthropic | 从 magpie `ir.go` 参考改造 IR（`Request`、`Message`、`Part`、`Tool`、`Event`、`Usage`）；`chat.go`、`anthropic.go` 的 parse / render；先非流式再流式；工具调用、推理内容；转发到 Chat 协议上游的流式请求自动加上 `stream_options.include_usage: true`，否则 OpenAI 兼容的上游在流式模式下不返回 token 数，用量全是 0（参照 magpie `chat.go`）；推理状态的往返，IR 里留好不透明字段（§7.8） | Claude Code 用 Anthropic 协议访问只有 Chat 协议的 provider（如 DeepSeek 的 Chat 端点），完成多轮工具调用，其中至少一次开着推理 |
| G3 Responses 与 Gemini | `responses.go`、`gemini.go`；推理档位映射（`effort_*`、`reasoning_*`、`thinking_*` 只取通用部分）；这两种协议的推理状态字段（`encrypted_content`、`thoughtSignature`，§7.8）；Responses 的 `previous_response_id` 依赖上游保存的历史，网关不保存，转到其他协议时无法还原，遇到时返回 `400` 并说明原因 | Codex（Responses 协议）访问 Chat 协议的 provider，并确认 Codex 在 API Key 模式下不依赖 `previous_response_id`；Gemini CLI 访问 Anthropic 协议的 provider |
| G4 候选与回退 | 多 key 候选；`holdWriter`（确认上游正常前不向客户端写）；失败分类和冷却阶梯（30m → 2h → 8h → 1d → 3d → 1w），写 `state/rests.json`；请求体停滞检测和 HTTP/2 ping | 用假上游模拟 429、5xx、超时、中途断流，验证切换和冷却 |
| G5 路由组与策略 | 路由组、`auto/<model>`；`routes` 包（`order`、`rotate`、Smart 中与额度无关的部分）；亲和（`state/affinity.json`，会话怎么识别见 §7.7） | 组内成员按策略轮换；同一会话粘在同一个 key 上 |
| G6 并发与周边 | 每个 key 的并发和排队、patience；流式心跳和代理相关的 header（D16）；流式请求首字节前的等待上限（§7.6）；`count_tokens` 的估算（上游不是 Anthropic 协议或不支持计数时）；Gemini 的 `countTokens`（上游是 Gemini 协议时转发，否则用同一套估算，参照 magpie `gemini.go`）；路由 trace；`/api/v1/concurrency` 的进行中请求数 | 15 秒无输出时发心跳；首字节前超过上限时返回 `504`；`count_tokens` 和 Gemini 的 `countTokens` 在 provider 不支持时返回估算值 |

### 7.5 协议转换的测试矩阵

用假上游（`httptest.Server`，回放录好的响应）测四种客户端协议 × 四种上游协议，每个组合覆盖：

- 非流式、流式；
- 纯文本、工具调用（单个、并行多个）、工具结果回传；
- 推理内容（有推理的模型）；
- 推理 + 工具调用的多轮往返：上一轮的推理状态能带回上游；带不回时，请求仍然能被上游接受（§7.8）；
- 图片输入（base64 和 URL；Claude Code 里贴截图很常见）；
- 用量字段（输入、输出、缓存读写、推理 token）；
- 上游错误（400、401、429、500、中途断流）转成客户端协议的错误形状。

请求和响应用 golden 文件保存。magpie 的测试 fixture 是 MIT 许可，可以参考或移植，保留来源说明。

### 7.6 流式经反向代理（D16）

- 流式响应带 `X-Accel-Buffering: no`、`Cache-Control: no-cache`，每个事件写完立即 flush。
- 开始输出后，上游超过 15 秒没有新内容时发心跳：Chat、Responses、Gemini 发 SSE 注释 `: ping`，Anthropic 发 `event: ping`。还没开始输出时不发。Gemini 的 `streamGenerateContent` 不带 `alt=sse` 时返回的是 JSON 数组流，没法插入注释行，这种情况不发心跳。
- 首字节之前没有心跳，所以这一段有总的上限：流式请求从收到到开始输出（排队、换候选、等上游的响应头）最多等 `firstByteTimeout`，默认 55 秒，实例级设置，`0` 表示不限。超过时不再尝试新的候选，中止当前的尝试，返回 `504`（按请求协议的错误形状）。默认值低于 nginx 默认的 60 秒读超时。
- 非流式请求没有办法保活，也不受上面这个上限约束：整段回复生成完之前没有输出，经反向代理调用耗时长的模型时可能被代理断开。这条限制写进部署文档，建议改用流式或调大代理的超时。
- 管理面的 `/api/v1/events` 同样处理。

### 7.7 亲和的会话标识

亲和要把同一个对话的请求粘在同一个 key 或账号上，保住厂商的 prompt cache，前提是认出哪些请求属于同一个对话。参照 magpie `affinity.go`、`session_cap.go`，按顺序取：

1. 客户端自己的会话头：`x-claude-code-session-id`（Claude Code）、`session_id`（Codex）、`x-opencode-session`（OpenCode）、`x-session-id` 等。完整列表参照 magpie 的 `sessionHeaders`，首批只放这 4 个 Agent 用到的；
2. `X-Birdie-Session`：给自己写的客户端用；
3. 都没有时，用对话开头（system 和第一条用户消息）的哈希。后面每一轮请求都会原样带上开头，所以同一个对话得到同一个值。

会话标识和调用方 key 的 id 一起组成亲和的键，不同 key 之间不共享。

### 7.8 推理状态的往返

带推理的模型在多轮工具调用里，要求把上一轮的推理状态原样带回来，否则上游会拒绝请求：

| 协议 | 要带回的内容 |
| --- | --- |
| Anthropic | thinking 块的 `signature`，以及 `redacted_thinking` 块 |
| Responses | reasoning 项的 `encrypted_content` |
| Gemini | 函数调用上的 `thoughtSignature` |
| Chat | 有的上游要求回传 `reasoning_content` |

这些内容对网关是不透明的，只有原来的上游认得。它决定 IR 的形状，所以不按“厂商怪癖遇到再加”处理，G2 设计 IR 时就定下来（参照 magpie 的 `reasoning_carry.go`、`gemini_signature.go`、`gemini_sigstore.go`）。

IR 的推理 `Part` 带一个不透明字段：来源（上游协议、provider）加原始内容。按下面的顺序处理：

1. **同协议**：原样转发，不经过 IR，状态自然保留。
2. **客户端协议有位置带回**（Anthropic、Responses、Gemini）：把上游的状态连同来源一起封装，放进客户端协议的对应字段；下一轮请求里取出来，来源和这次要发往的候选一致才还给上游，不一致就不带。
3. **客户端协议没有位置**（Chat Completions）：Daemon 按工具调用的 id 把状态暂存在内存里，有条数上限和过期时间，下一轮按 id 找回。
4. **找不回来**（Daemon 重启过、已过期、这一轮换了候选）：去掉这段推理，并按上游的要求把请求调整到能被接受的形式（例如这一次请求不开推理），不把注定被拒绝的请求发出去；路由 trace 里记一笔。

亲和（§7.7）让同一个对话尽量落在同一个候选上，所以第 4 种情况应当少见。封装的格式、暂存的上限、各上游具体怎么降级，在 G2 的子系统设计文档里定，并以实测为准。

## 8. 管理 API v1

### 8.1 约定

- 只在管理端口提供，前缀 `/api/v1`；契约是 `pkg/api` 里的 Go 类型（architecture.md §4.2）。
- 请求和响应都是 JSON，字段用 camelCase，时间用 RFC 3339。
- 错误统一为 `{"error":{"code":"…","message":"…"}}`，`code` 是稳定的字符串，桌面端按它处理；`message` 给人看。
- **并发修改**：一个实例可以被多台设备同时管理（D8）。可修改的资源都带 `revision`，`PUT` 时必须带上读到的 `revision`，和当前值不一致时返回 `409 revision_conflict`，由客户端重新读取后再改。
- 列表接口一次返回全部，用量明细除外（用游标分页）。
- 响应里永远不出现凭证原文：provider 的 key 只返回 `id`、`name` 和末尾 4 位。
- **修改时保留凭证**：客户端读不到凭证原文，所以 `PUT /providers/{id}` 里的 key 按 `id` 对应：不带 `secret` 的保留原值，带了才覆盖；新 key 没有 `id`，必须带 `secret`；请求里没有出现的 key 删除。插件账号设置里的密文字段同理。

### 8.2 接口清单

| 资源 | 方法和路径 | 说明 |
| --- | --- | --- |
| 实例信息 | `GET /info` | `version`、`apiVersion`、`capabilities`、`instanceId`（来自 `instance.json`）、`hostname`、`inferenceURL`、`build`（`official` / `custom`）、`inferenceListen`（推理端口实际监听的地址；`inferenceURL` 为空时桌面端用它的端口拼预填值）、`plugins`（模块路径、版本、校验和，取自 BuildInfo）、当前请求用的管理 header 组 id 和组名（桌面端据此在 `GET /keys` 里认出自己签发的 key） |
| 健康检查 | `GET /healthz`（不在 `/api/v1` 下） | 免认证，返回 `{"instanceId":"…","plane":"admin"}`，不含其他信息；推理端口上同样有（§7.1，D36） |
| 事件 | `GET /events` | SSE，事件类型见 §8.3 |
| 管理 header | `GET /admin-headers` | 组 id、组名、header 名、创建时间 |
| | `POST /admin-headers` | `{name, header?}`，响应里返回组 id 和明文，明文只这一次 |
| | `POST /admin-headers/{name}/rotate` | 响应里返回新明文 |
| | `DELETE /admin-headers/{name}?revokeKeys=` | 不能删除当前请求自己用的那一组，避免把自己锁在外面。`revokeKeys=true` 时先吊销 `owner` 是这一组的所有 key，再删这一组，响应里返回被吊销的 key 的 id 和名字；中途失败时重试即可，已吊销的不会重复处理。不带时 key 保留，`GET /keys` 里标出 `ownerRemoved: true` |
| API Key | `GET /keys` | 每个 key 带 `owner`（组 id）和 `ownerName`（按组 id 现查的组名）；签发它的那一组已经被删掉时 `ownerName` 为空，带 `ownerRemoved: true` |
| | `POST /keys` | `{name, models?}`；Daemon 把这次请求所用管理 header 的组 id 记为 `owner`（§5.2）。只签发，不动已有的 key，同一 `owner` 下允许暂时有同名的；响应里返回 `id` 和明文，明文只这一次 |
| | `DELETE /keys?name=&keep=` | 吊销当前 `owner` 名下、名字是 `name`、除 `keep`（一个 key id）以外的所有 key；幂等，返回被吊销的 id 列表。桌面端把新 key 写进 Agent 配置之后调用，清掉旧 key 和重装留下的孤儿 key（architecture.md §3.1、§4.3） |
| | `DELETE /keys/{id}` | |
| 预设 | `GET /presets` | |
| Provider | `GET /providers`、`POST /providers` | |
| | `GET /providers/{id}`、`PUT /providers/{id}`、`DELETE /providers/{id}` | 删除前如果有路由组引用它，返回 `409` 并列出这些组 |
| | `POST /providers/{id}/test` | §6.4 |
| | `POST /providers/{id}/models/refresh` | 立即从厂商拉取模型列表 |
| 路由组 | `GET /groups`、`POST /groups`、`GET/PUT/DELETE /groups/{id}` | 自动发现组 `auto/*` 只读，出现在 `GET /groups` 里，带 `auto: true` |
| 模型 | `GET /models` | §6.3 |
| 模型目录 | `GET /catalog`、`POST /catalog/refresh` | 目录的来源（`bundled` / `cache` / `models.dev`）、规模、最近一次更新失败的原因；立即更新一次 |
| 路由 | `GET /routes?limit=` | 最近的路由 trace，内存里保留最近 1,000 条 |
| | `GET /rests`、`DELETE /rests/{key}` | 查看和清除冷却 |
| | `GET /concurrency` | 进行中的请求数，桌面端升级本地 Daemon 时据此等空闲（D32） |
| 用量 | `GET /usage/summary?from=&to=&by=&tz=` | 按天、模型、provider、key 汇总的 token 和花费；`by` 可以组合。`tz` 是 IANA 时区名（如 `Asia/Shanghai`），决定按天汇总时一天从几点算起，默认 UTC；桌面端传自己的时区，因为远端实例常常在另一个时区。没有价格的记录单独计数，标为未计价 |
| | `GET /usage/records?from=&to=&cursor=&limit=` | 明细，游标分页 |
| 插件 | `GET /plugins` | 每个编进来的插件：id、模块路径、版本、校验和、启用状态、确认状态、界面声明（`decl`，§9.1）。未确认的插件没有界面声明，只有取自 BuildInfo 的字段（§9.2） |
| | `PUT /plugins/{id}` | `{enabled?, confirm?: {module, version}}`；确认时模块和版本必须和正在运行的一致（D26） |
| 订阅账号 | `GET /accounts` | 插件、显示名、状态（`ready` / `needs-reauth` / `error` …），不含凭证 |
| | `POST /accounts/authorize` | `{plugin, method, account?}`，返回 `{authId, url, mode, userCode?, instructions}`，`mode` 是 `paste` 或 `device`（architecture.md §5.2、D35）。`account` 是要重新授权的账号 id，新增账号时不带。插件给的 `url` 不是 `https://` 时返回错误，不交给客户端。`device` 方式下 Daemon 在后台等待完成，结果经 SSE `account.changed` 推送，用 curl 时也可以查 `GET /accounts` |
| | `POST /accounts/authorize/{authId}/paste` | `{input}`：用户粘贴的回调地址（浏览器地址栏里的整个 URL）或纯授权码，原样交给插件的 `Finish`；`state` 不匹配、授权码过期时返回明确的错误码。`Finish` 返回的 `Subject` 和已有账号相同时更新那个账号，不新建；发起时带了 `account` 而 `Subject` 对不上时返回 `account_mismatch`，不改任何东西（§9.1） |
| | `DELETE /accounts/authorize/{authId}` | 取消授权流程 |
| | `PUT /accounts/{id}/settings` | 按插件声明的 schema 校验 |
| | `DELETE /accounts/{id}` | |
| 设置 | `GET /settings`、`PUT /settings` | 实例级设置，M1 只有两项：`firstByteTimeout`、`usageRetentionMonths`；`PUT` 带 `revision`（[../subsystems/settings.md](../subsystems/settings.md)） |

### 8.3 SSE 事件

| 事件 | 内容 |
| --- | --- |
| `config.changed` | 哪类资源变了（`providers` / `groups` / `keys` / `admin-headers` / `plugins` / `accounts` / `settings`）、新的 `revision` |
| `route` | 一条路由 trace：请求的模型、候选、冷却、最终是谁回答的、耗时 |
| `usage` | 一条新的用量记录 |
| `account.changed` | 账号状态变化，包括授权完成 |
| `plugin.progress` | 插件推送的进度（§9.2） |
| `ping` | 15 秒一次的心跳 |

连接时可以带 `Last-Event-ID`，服务端在内存里保留最近一段事件用于补发；补不上时发 `resync`，客户端重新拉取全部数据。

### 8.4 `apiVersion`

M1 和 M2 期间桌面端还在开发，管理 API 肯定会改，所以这段时间 `apiVersion` 用 `0.x`，不承诺兼容；M2 发布时定为 `1.0`（2026-12-07 M2 计划评审改为 M3 发布时，见 [../m2/01-plan.md](../m2/01-plan.md) §11.1 第 17 条），之后按 architecture.md §4.2 的兼容策略执行（§12 第 3 条，architecture.md §4.2 已同步写明这个开发期例外）。

## 9. 插件宿主与构建

### 9.1 `pkg/plugin` v0

按 architecture.md §2.4 的接口草案实现：`Factory`、`Register`、`Host`、`Plugin`、可选接口 `Quoter`，统一的错误类型（`ErrUnauthorized`、需要重新授权、额度用完、厂商拒绝）。`SessionAware` 在 M1 不定义。

**授权**：`Finish(ctx, authID, input)` 的 `input` 在 `paste` 方式下是用户粘贴的原文，在 `device` 方式下为空（插件在 `Finish` 里轮询厂商，直到完成、超时或 ctx 取消）。`pkg/plugin` 提供辅助函数：从回调地址或纯授权码里取出 `code` 并校验 `state`；地址里带 `iss`（RFC 9207，Codex 实测会带）时校验它等于插件声明的授权服务器，不等就拒绝，没带时不报错；统一错误里加上“厂商暂不接受设备码”，桌面端据此提示改用 `paste`。

**账号标识**：`Credential` 除了插件自己的内容，还带两个标识（architecture.md §2.4）。

- `Subject`：厂商一侧稳定的账号标识，插件在 `Finish` 里填写。宿主按（插件 id，`Subject`）识别账号：相同就更新原账号的凭证，设置和用量记录都保留，重新授权就是这样完成的；插件返回空的 `Subject` 时 `Finish` 按失败处理。Codex 原型用 `<chatgpt_account_id>/<chatgpt_user_id>`（[05-codex-signin-notes.md](05-codex-signin-notes.md) §3）。
- `RefreshAfter`：插件建议的下次刷新时间，插件在 `Finish` 和 `Refresh` 里填写（Codex 取厂商返回的 `earliest_refresh_at`，实测是 access token 过期前 1 天）。宿主只在过了这个时间、或 `Do` 返回 `ErrUnauthorized` 时调用 `Refresh`，不在每次启动或每次请求时刷新；零值表示只在 401 时刷新。
- `Account`：宿主分配的账号 id，由宿主填好再传给 `Refresh`、`Models`、`Do`，插件用它调用 `Host.Settings(account)` 和 `Host.Progress(account, …)`。

**插件的协议**：`Info` 里声明插件收发哪种协议（`chat` / `responses` / `anthropic` / `gemini` 之一）。网关把请求渲染成这种协议的请求体交给 `Do`，`Do` 返回的 `*http.Response` 也按这种协议解析，所以插件账号和普通 provider 共用 §7 的协议转换。例如 Codex 插件声明 `responses`。插件协议和上面的账号标识，是 W10 最先要定下的两个接口点。

`pkg/plugin/decl` 放界面声明类型：授权方式（`paste` / `device`，D35）、设置项 schema、`Quota`、`Progress`、错误码。

`pkg/plugin/plugintest` 在 M1 只放一个最小骨架：假的厂商服务器，加“授权 → 列模型 → 一次流式请求”这一条用例，供 Codex 原型使用。完整的一致性测试在 M3。

### 9.2 宿主（`internal/daemon/account`）

| 职责 | 做法 |
| --- | --- |
| 注册 | `Register` 时用 `runtime.Caller` 取调用者的包路径，按最长前缀匹配 BuildInfo 里的模块，记下“id → 模块路径”；两个模块注册同一个 id 时启动失败并列出两者（D24） |
| 确认 | 新模块是 `unconfirmed`，不加载账号、不列模型，请求返回 `plugin_unconfirmed`；同一模块换版本照常服务，启动日志打印版本变化（D26）。未确认的插件不调用 `Factory`，所以也没有 `Info()`：`GET /plugins` 对它只返回取自 BuildInfo 的模块路径、版本、校验和，确认后才调用 `Factory` 并读取界面声明 |
| 启用 | 确认和启用是两个独立的状态。编进来的插件默认启用，`plugins.json` 只记被关掉的（`disabled`），所以用 `BIRDIE_TRUSTED_PLUGINS` 确认的插件启动后直接服务，不用再调管理 API；关掉后账号保留，模型不列出，请求返回 `404` |
| 账号标识 | 按（插件 id，`Subject`）识别账号，相同就更新不新建；调用插件前把账号 id 填进 `Credential.Account`（§9.1） |
| 授权地址 | `Authorize` 返回的 `url` 不是 `https://` 时按插件错误处理，不交给客户端（architecture.md §5.2） |
| id 冲突 | 插件 id 和已有 provider 的 id 相同时（例如换了二进制后新编进来的插件），provider 照常服务；插件的账号停用，模型不列出，`GET /plugins` 和启动日志里报 `plugin_id_conflict`。用户把 provider 改名后，插件自动恢复 |
| 凭证 | 由宿主保存（`accounts.json`，加密）；插件不自己落盘 |
| 刷新 | 同一账号的 `Refresh` 串行执行（single-flight）；新凭证原子写盘之后才给后续请求用。刷新一旦发出，就不随触发它的请求取消：用独立的 context（有上限，例如 30 秒）等到回复并落盘。厂商每次刷新都轮换 refresh token 时，丢掉一次回复就只剩已经作废的旧 token，账号会掉线（magpie 的教训，见 [03-lessons.md](03-lessons.md)、[04-codex-signin-checklist.md](04-codex-signin-checklist.md)） |
| 401 重试 | `Do` 返回 `ErrUnauthorized` 时刷新一次再重试，前提是还没向客户端写出响应 |
| 进入路由 | 插件账号作为候选进入 §7.3 的同一条链路，享有回退、冷却、并发控制 |
| 隔离 | 调用插件的每个入口都 `recover`；panic 记日志，把该账号标为 `error`，其他请求不受影响 |
| Host 能力 | `DataDir()` 指向 `plugins/<id>/`；`Logger()` 过滤凭证；`HTTPClient()` 遵循代理环境变量；`Settings()`；`Progress()` 推 SSE |

### 9.3 `pkg/birdied.Main()` 与 `birdie-build`

- `pkg/birdied.Main()` 包含参数解析、运维子命令和 `serve`。`cmd/birdied` 只调用它，编出来的是纯净版（D29）。
- `birdie-build`（architecture.md §2.4）：
  - 参数：`--birdie <version>`、`--with <module>[@version|=<本地路径>]`（可重复）、`--accept-community-plugins=yes`、`--out`；
  - 在临时目录生成 `go.mod` 和 `main.go`，执行 `go mod tidy`、`go build`，生成的 `go.mod` / `go.sum` 留在输出目录；
  - 构建前检查：插件的依赖图里没有主 module；插件要求的 `pkg/plugin` 次版本和 `--birdie` 所用的一致（v0 规则）；
  - 终端里列出插件和风险说明，要求确认；非交互环境没有 `--accept-community-plugins=yes` 时直接失败；
  - 开发期间 `--birdie` 可以指向本地主仓库路径，方便在发版前联调（§9.4）。

### 9.4 版本与发版顺序

`birdie-build` 生成的 `go.mod` 把主 module 当作普通依赖引用，而 Go 会忽略依赖模块里的 `replace`。所以主 module 发版时，`go.mod` 里 require 的 `pkg/plugin` 必须是真实存在的 tag，不能靠 `replace` 指向本地目录。

- **开发时**：主 module 的 `go.mod` 可以 require `v0.0.0`，由仓库里的 `go.work`（`use . ./pkg/plugin`）解析到本地目录。`pkg/plugin/v0.1.0` 已于 2026-12-06 打出，主 module 和 `test/fakeplugin` 都 require 它，CI 每次推送都检查脱离 `go.work` 能编译；`pkg/plugin` 的接口改了而没打新 tag 时，这项检查会失败。
- **发版顺序**：`pkg/plugin` 有改动时，先打 `pkg/plugin/vX.Y.Z`；再把主 module 的 `go.mod` 改为 require 这个 tag；最后给主仓库打 `vA.B.C`。发版 CI 检查 `GOWORK=off go build ./...` 能通过，确认不依赖 `go.work`。
- **本地联调**：`--birdie` 指向本地主仓库时，`birdie-build` 在生成的 `go.mod` 里同时 `replace` 主 module 和 `pkg/plugin`（`<主仓库>/pkg/plugin`）两个本地路径；插件用 `--with <module>=<本地路径>`。
- **构建工具之前的插件测试**：W10 做插件宿主时 `birdie-build` 还没有，先在 `test/` 下放一个测试专用的 `main`，直接 import 假插件。

### 9.5 Codex 插件原型（私有，不发布）

- 独立的私有仓库，只依赖 `pkg/plugin`。
- 只做 M1 完成标准需要的部分：新授权（先实现 `paste`，再实现可选的 `device`，D35）、列模型、一次对话（Responses 形状，流式）。刷新先做最简单的版本，用来验证宿主的串行刷新。
- 从 magpie 源码（`provider/signin.go`、`codex_device_signin.go`，快照 `d953890`）已经确认的登录方式：
  - 浏览器登录：OAuth 授权码 + PKCE，授权地址 `https://auth.openai.com/oauth/authorize`，回调地址固定为 `http://localhost:1455/auth/callback`；用授权码换回 `id_token`、`access_token`、`refresh_token`。对应 `paste`。
  - 设备码登录：`/api/accounts/deviceauth/usercode` 取用户码，轮询 `/api/accounts/deviceauth/token` 拿到授权码和 verifier，再换 token；用户码 15 分钟有效。对应 `device`。厂商可能暂停这种方式。
- 开工时还要实测的：client id 和 scope 是否仍与 magpie 一致、设备码当前是否可用、token 的有效期、refresh token 是否每次刷新都会轮换。结果写进 `docs/m1/` 下的一份笔记，作为 M3 正式插件的输入。**已于 2026-12-06 实测**，见 [05-codex-signin-notes.md](05-codex-signin-notes.md)：参数全部仍然有效，设备码可用，access token 10 天，refresh token 每次轮换。
- 参考 magpie 的 `provider/codex_*.go`、`provider/signin*.go`、`gateway/codex_*.go`，去掉读 `~/.codex/auth.json` 等所有读本机凭证的代码（D20）。
- **目的是检验接口**：把原型实现过程中发现的 `pkg/plugin` 接口问题记下来，在 M1 结束前改进接口。

## 10. 测试策略

| 层次 | 做法 |
| --- | --- |
| 单元测试 | 每个包自己的测试；文件相关的测试用 `testenv` 把 HOME、XDG、APPDATA 指向临时目录，绝不碰真实的用户目录 |
| 协议转换 | §7.5 的矩阵 + golden 文件 |
| 路由 | 假上游模拟各种失败；冷却阶梯和策略用可控的时钟测试 |
| 管理 API | 用 `pkg/client` 调用，每个接口至少覆盖成功、`401`、参数错误、`409` |
| e2e | `test/e2e`：编译并启动真实的 `birdied`（`--listen 127.0.0.1:0`，从 `runtime.json` 读端口），加假上游，用 `/healthz` 等它就绪，走完整流程：生成管理 header → 添加 provider → 签发 key → 四种协议各发一次请求 → 查用量；运维子命令在 Daemon 运行时正常执行，Daemon 停止后和换一个系统用户执行时分别得到对应的错误和退出码；SIGTERM 时进行中的流正常结束 |
| 插件 | `test/e2e` 里用一个测试专用的假插件（放在 `test/` 下的独立 module），经 `birdie-build` 编进去，验证注册、确认、授权、请求、panic 隔离 |
| 真实 Agent | 每个 G 步骤完成后，手动用 Claude Code、Codex、Gemini CLI、OpenCode 各验证一次；步骤记在 `docs/m1/` 的验收笔记里 |

## 11. 工作分解

“规模”是相对大小（S < M < L < XL），用来看哪里是大头，不是工期估计。

| # | 工作包 | 依赖 | 规模 | 主要产出 | 验收 |
| --- | --- | --- | --- | --- | --- |
| W0 | 骨架与 CI | — | S | §3 的目录、`go.mod`、`go.work`、依赖规则测试、CI | 空骨架上 CI 全绿；故意加一条违规 import，依赖测试能报出来 |
| W1 | 共享工具与存储 | W0 | M | `internal/x/*` 移植、`atomicfile`、`config`、`store`、`daemon.lock`、`instance.json` | 读失败不当作空的测试；Windows 上 rename 竞态测试通过 |
| W2 | 认证 | W1 | S | `auth`：管理 header 和 API Key 的生成、哈希、校验，`admin-headers` 和 `keys.json` 的读写 | 单元测试：只存哈希、常量时间比较、header 名不区分大小写；key 的 `owner` 记组 id，按名字清理只吊销同一 `owner` 下除 `keep` 以外的 key；`rotate` 后归属不变；删掉一组再用同名 `add`，新的一组清理不到旧组的 key；`keys.json`、`admin-headers` 读失败时只回退到 `lastgood` |
| W3 | 管理 API 框架、控制 socket、运维子命令、启停 | W2 | M | 两个 `http.Server`、控制 socket（§5.4）、`birdied admin-header` / `version`、启动和优雅退出（§4.5）、`runtime.json`、`--log-file` 和轮转、`/healthz`（两个端口）、`/info`、`/events`、`/admin-headers`、`/keys`、`pkg/api`、`pkg/client` | 新启动的 Daemon 上用 `birdied admin-header add` 生成第一组 header，立即可用；用 curl 完成管理 header 和 key 的全部操作；Daemon 没在运行、没有权限时子命令给出对应的错误和退出码；三个平台上控制 socket 都能用；SIGTERM 时进行中的流正常结束；`/healthz` 不带任何凭证也返回 `instanceId`；两台设备（两组管理 header）签发同名 key 后各自清理，互不影响；`admin-header remove --revoke-keys` 后，这台设备签发的 key 在推理面上立即返回 `401`，其他设备的 key 不受影响 |
| W4 | Provider 与预设 | W3 | M | `provider`、预设、`/providers`、`/presets`、`/models`（先不带目录元数据）、测试连接、按 provider 的出站代理 | 用 curl 从预设添加 provider，自动拉到模型列表；修改 provider 时不带 `secret` 的 key 保留原值；给 provider 指定代理后请求经它发出，设为 `direct` 时不走环境变量里的代理 |
| W5 | 推理面 G1–G3 | W4 | XL | 协议路由、模型名解析（含未列出的模型和裸模型名，§7.2）、IR（含推理状态的往返，§7.8）、四种协议的转换 | §7.4 G1–G3 的验收 + §7.5 的矩阵；裸模型名和列表里没有的 `<provider>/<model>` 都能路由 |
| W6 | 路由 G4–G6 | W5 | L | 候选、回退、冷却、策略、亲和、并发、心跳、首字节前的等待上限、trace | §7.4 G4–G6 的验收 |
| W7 | 路由组 | W6 | M | `group`、`auto/<model>`、`/groups` | 组和自动发现组都能路由 |
| W8 | 模型目录 | W4 | M | `catalog`：models.dev 下载和缓存、内置兜底、`/models` 补上元数据 | 断网时用缓存或兜底列表，`/models` 不为空 |
| W9 | 用量 | W5；计价要等 W8 | M | `usage` 账本（§4.4）、计价、`/usage/*`、SSE `usage` 事件 | 每次尝试一条记录；流式请求的 token 不为 0；花费按目录价格计算；探测请求不计费；按 `tz` 汇总正确（包括偏移半小时的时区）；汇总读内存聚合，不扫账本文件 |
| W10 | 插件宿主 | W6 | L | `pkg/plugin` v0（先定插件协议，§9.1）、`account`、`/plugins`、`/accounts`、`birdied plugins` | 用测试专用的 `main` 引入假插件（§9.4），完成注册、确认（三种方式）、授权（`paste` 和 `device` 两种方式）、重新授权（`Subject` 相同时更新原账号，对不上时返回 `account_mismatch`）、请求、panic 隔离；触发刷新的请求中途取消时，刷新照样完成并落盘；未确认的插件没有被调用 `Factory`；非 `https://` 的授权地址被拒绝 |
| W11 | 构建工具与发版流程 | W10 | M | `pkg/birdied.Main()`、`birdie-build`、发版检查（§9.4） | 用 `birdie-build` 编进假插件；`go version -m` 里能看到插件模块，纯净版里没有；本地联调模式能同时替换主 module 和 `pkg/plugin`；`GOWORK=off go build ./...` 通过 |
| W12 | Codex 原型 | W11 | M | 私有仓库、登录方式核实笔记、接口问题清单 | M1 完成标准第 3 条 |
| W13 | 收尾 | 全部 | M | e2e 全流程、子系统设计文档、`THIRD_PARTY_NOTICES`、M1 验收笔记 | §1.1 四条完成标准全部通过 |
| W14 | 桌面端技术验证 | —（接真实 Daemon 的部分等 W3） | M | `spike/desktop/` 下的原型（独立 module，不进 `go.work`，验证完可以删）：侧边栏外壳、provider 表格、用量图表、设置页（[../desktop-ui.md](../desktop-ui.md) §6），加上钥匙串读写、托盘、用户级服务的安装和启动；结论笔记 | macOS、Windows、Linux 各跑一遍，渲染、中文输入法、高 DPI、钥匙串、托盘、服务安装每一项都有明确结论，写进 `docs/m1/` 的笔记；有不通过的项时，在 M2 开工前重新评估 D5 |

依赖关系：

```
主线：W0 → W1 → W2 → W3 → W4 → W5 → W6 → W7
目录：W4 → W8
用量：W5 → W9（计价部分等 W8）
插件：W6 → W10 → W11 → W12
验证：W14（和主线并行）
收尾：W13
```

- W8（模型目录）只依赖 W4，和 W5、W6 并行，不卡推理面；G1 原样透传用不到它。
- W9 的账本写入在 W5 之后就能开始，计价等 W8 完成后补上。
- W10 的 `pkg/plugin` 接口和 `decl` 不依赖推理面，可以在 W3 之后提前写；接入路由要等 W6。
- Codex 登录方式的核实（W12 的第一步）不依赖任何代码，可以随时做，越早越好。
- W13 已于 2026-12-06 完成，验收结果见 [08-acceptance.md](08-acceptance.md)：四条完成标准全部通过（第 1 条在容器里用真实的 Claude Code 和 Codex CLI 验收，Gemini CLI 未测）。W13 补上了没有工作包认领的 `/settings`（`firstByteTimeout`、用量保留月数，见 [../subsystems/settings.md](../subsystems/settings.md)），e2e 加了全流程和 SIGTERM 时进行中的推理流，新增 curl 走查脚本 `test/manual/curl-walkthrough.sh`。
- W12 已于 2026-12-06 完成，结果见 [07-codex-prototype.md](07-codex-prototype.md)：原型在本机的独立仓库 `~/Documents/Codespace/birdie-plugin-codex`（私有仓库 github.com/jorben/birdie-plugin-codex，不发布），`birdie-build` 编进后用浏览器授权（paste）完成了一次新授权和流式、非流式、跨协议的对话，M1 完成标准第 3 条通过。设备码没走通（账号要在安全设置里开启设备代码登录）。实测发现 Codex 后端的流式回复不带 `text/event-stream`，网关改为在类型不明时按开头判断；`pkg/plugin` 的接口问题清单在笔记 §3，改动留给 v0.2。
- W11 已于 2026-12-06 完成，设计见 [../subsystems/build.md](../subsystems/build.md)。实现时的取舍：生成的 `go.mod` / `go.sum` / `main.go` 留在 `<out>.build/`（不直接写进输出目录，免得把当前目录变成 Go module）；“插件不依赖主 module”按包的 import 图检查（模块之间的 require 不会把代码编进来），另外检查最小版本选择没有把 `--birdie` 换成插件 require 的更新版本；没有 `--with` 时直接编 `cmd/birdied`，得到和官方一样的纯净版；`build/Dockerfile` 和 `build/VERSION` 留到 M3（Docker 镜像在 M3，而且要等主仓库打出第一个 tag）；发版检查是 CI 里推 `v*` tag 时运行的 `release check`。
- W7 已于 2026-12-06 完成，设计见 [../subsystems/groups.md](../subsystems/groups.md)。实现时的取舍：组的成员是 `<provider 或插件>/<model>[:<effort>]`、`auto/<model>` 或 `group/<id>`（嵌套最多 8 层，保存时拒绝环）；组的候选是所有成员的所有 key，策略、亲和、冷却、并发都复用 W6 的链路，亲和额外记下回答的成员；`auto/<model>` 按 provider 的顺序用 `order`；API Key 不允许组名时只留下它允许的成员；provider 被组引用时不能删除，改名时成员跟着改；没有迁移 magpie 的规则、分类器、`Match` 模式和 `Former`。
- W10 已于 2026-12-06 完成，设计见 [../subsystems/plugins.md](../subsystems/plugins.md)。实现时的取舍：`plugin.Info` 是 `decl.Info` 的别名（全部是界面可读的数据）；插件账号以“一个插件 = 一个 provider、一个账号 = 一个 key”的形式进入 W6 的路由，请求改调插件的 `Do`；插件的统一错误转成对应状态码的回复，交给普通的失败分类和冷却；账号的 `error` 状态不剔除候选，下次成功时自动恢复；插件账号的用量记 token 不计价；`paste` 的 `Finish` 也不随请求取消；测试插件放在独立 module `test/fakeplugin`（加进 `go.work`），它的 `cmd/birdied-fake` 就是 §9.4 说的测试专用 `main`。主 module 开始依赖 `pkg/plugin`，随后打了 `pkg/plugin/v0.1.0` 并改为 require 它（§9.4）。
- W6（G4–G6）已于 2026-12-06 完成，设计见 [../subsystems/routing.md](../subsystems/routing.md)。实现时的取舍：5xx、过载、断流不立即冷却，同一请求换了 key 成功才记（都失败时一个都不记）；冷却中的 key 排到最后而不是剔除；`smart` 按进行中的请求数、最近的失败、首字耗时排序；`firstByteTimeout` 先做成启动参数 `--first-byte-timeout`；并发都满时在排第一的候选上排队，`queueWait` 没设时 30 秒；`count_tokens` 的估算保持 W5 的做法。
- W5（G1–G3）和 W9 已于 2026-12-06 完成代码和自动化验收，设计见 [../subsystems/gateway.md](../subsystems/gateway.md)、[../subsystems/usage.md](../subsystems/usage.md)，验收笔记见 [06-gateway-acceptance.md](06-gateway-acceptance.md)。还缺用真实 Agent 和真实厂商 key 的验收（笔记里列了步骤）。实现时的取舍：不搬 magpie 的 gateway，按它的协议形状重写一套精简的 `wire`（IR + 四种协议）；推理状态封装成 `bd1.` 开头的串放进客户端协议的对应字段，Chat 客户端按工具调用 id 暂存；上游协议优先选和客户端相同的，否则按 Anthropic → Responses → Chat → Gemini；请求体不支持 zstd（返回 415）；`count_tokens` 在上游不支持时先给粗估算（G6 再改进）；账本暂不按保留期清理（等 `/settings`）。
- W4、W8 已于 2026-12-06 完成，设计见 [../subsystems/providers-catalog.md](../subsystems/providers-catalog.md)。实现时的取舍：预设里的 Kimi、MiniMax、百炼用“区域”区分国内站和国际站，智谱、火山方舟用“套餐”区分按量和 Coding Plan；模型目录的兜底快照是精简过的 models.dev 数据（约 20 KB），不是手写的列表；加了 `--catalog-url` 和 `GET/POST /catalog`。
- W1–W3 已于 2026-12-06 完成，设计见 [../subsystems/](../subsystems/)：`store.md`、`auth.md`、`daemon-server.md`。实现时的取舍：推理端口在 W5 之前已经先认证 API Key（无效 401、有效 404），W3 的“吊销后立即 401”验收靠它；参数错误的退出码定为 64。
- W14 已于 2026-12-06 完成（接真实管理 API 的部分等 W3 后补），结论见 [02-desktop-spike.md](02-desktop-spike.md)：D5 保留。
- W14 不依赖 Daemon 的代码：先用假数据做界面，W3 完成后接上真实的管理 API，它对 `pkg/client` 的反馈趁 `apiVersion` 还是 `0.x` 时合入（§8.4）。和 W0–W3 同时起步，越早越好：D4 和 D6 去掉了 Web UI 和 CLI，桌面端是唯一的界面，它做不出来就没有退路。

**自用节点**：W0–W5 完成，再加上 W9 的账本写入（先不计价），就可以把自己的 Agent 指向本地 `birdied` 日常使用。之后的工作包在真实使用中验证，尽早暴露协议转换的问题。

## 12. 评审确认的事项（2026-12-05）

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 1 | module 路径 | `github.com/jorben/birdie`，插件接口是 `github.com/jorben/birdie/pkg/plugin`；architecture.md 里主仓库的示例路径已同步替换 | 插件仓库的 `go.mod` 会依赖这个路径，越早定下越省事 |
| 2 | provider 的 key 是否加密存储 | 加密，和订阅凭证同一套机制（§4.4） | 代价很小，备份和同步盘泄露时多一层保护 |
| 3 | `apiVersion` | M1–M2 期间用 `0.x`，不承诺兼容；M2 发布时定为 `1.0`（§8.4；后改为 M3 发布时）；architecture.md §4.2 已同步 | 桌面端开发期间管理 API 肯定会改 |
| 4 | 用量账本的文件 | 按月分文件（`usage/2026-12.jsonl`），不用 magpie 的单个 `usage.jsonl`（§4.2） | 按月清理简单，汇总时只需读相关月份 |
| 5 | 插件 id 和 provider id | 共用一个命名空间（§6.1、§7.2）；冲突时插件的账号停用并报 `plugin_id_conflict`，provider 改名后恢复（§9.2） | 两者都是模型名的前缀，必须唯一 |
| 6 | 运维子命令怎么改数据 | 类似 docker CLI：只经本机控制 socket 请 Daemon 执行，从不自己改文件；Daemon 没在运行或没有权限时报对应的错误；`daemon.lock` 只用来保证一个数据目录只有一个 Daemon（§4.3、§5.4，architecture.md D34） | Daemon 是唯一的写入者，不需要监视文件，改动立即生效；控制 socket 靠文件权限授权，第一组管理 header 还不存在时也能用 |
| 7 | 新授权的方式 | 只有 `paste`（粘贴回调地址或授权码）和可选的 `device`；桌面端不监听本机回调端口（§8.2、§9.1、§9.5，architecture.md D35） | 本地、远端、curl 一套流程；不和 Codex CLI 抢 1455 端口；设备码可能被厂商关闭，只能作补充 |

### 12.1 第三轮评审（2026-12-06）

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 8 | 模型名解析 | 已知 provider 前缀下未列出的模型直接透传；裸模型名只有一个 provider 提供时路由过去，多个提供时等同 `auto/<model>`（§7.2） | 厂商的模型列表不全、Agent 的后台请求带裸名，都不该得到 `404`；magpie 的 `resolveIn` 也是这样做的 |
| 9 | 推理状态的往返 | IR 带不透明的推理状态，按“同协议透传 → 封装带回 → 暂存 → 降级”处理；测试矩阵加上多轮往返（§7.8、§7.5） | 它决定 IR 的形状，后补的成本最高；不带回时多轮工具调用会被上游拒绝 |
| 10 | API Key 的归属和清理 | key 记录签发它的那组管理 header（`owner`，第 20 条改为记组 id）；先签发，新配置写成功后再用 `DELETE /keys?name=&keep=` 清理同一设备下的同名旧 key，取代原来的 `replace: true`（§5.2、§8.2，architecture.md §3.1、§4.3） | 桌面端自报的设备名可能重复，两台设备会互相吊销；签发时就吊销旧 key，写配置失败时 Agent 手里的 key 已经失效 |
| 11 | 账号标识与重新授权 | `Credential` 带 `Subject`（插件填）和 `Account`（宿主填）；`POST /accounts/authorize` 可以带 `account`，`Subject` 对不上时返回 `account_mismatch`（§8.2、§9.1） | 原来 `needs-reauth` 的账号重新授权后是覆盖还是新建没有定义；`Do` 也不知道自己在为哪个账号工作 |
| 12 | 按 provider 的出站代理 | Provider 加 `proxy` 字段：空、`direct` 或代理地址（§6.1） | 国内和海外厂商混用时只靠全局环境变量很难配；迁移清单本来就写了“provider 配置” |
| 13 | 健康检查 | 两个端口都提供免认证的 `/healthz`，返回 `instanceId`（§7.1、§8.2，architecture.md D36）；监听通配地址且没设 `--public-url` 时 `inferenceURL` 为空（§4.1） | “401 就算连通”会把别的服务当成目标实例，然后把 key 写过去；`0.0.0.0` 不是能访问的地址 |
| 14 | 首字节前的等待上限 | 流式请求默认 55 秒（`firstByteTimeout`），超过返回 `504`；非流式请求的限制写进文档（§7.6） | 心跳只覆盖开始输出之后，首字节前可能超过反向代理的空闲超时 |
| 15 | 插件的确认和启用 | 两个独立的状态；编进来默认启用，`plugins.json` 记 `disabled`；未确认的插件不调用 `Factory`（§4.4、§9.2） | 默认关闭的话，`BIRDIE_TRUSTED_PLUGINS` 确认后仍要有人调 API，无人值守的场景不成立 |
| 16 | 日志文件 | 加 `--log-file`，自己按大小轮转（§2、§4.1） | launchd 不轮转，Windows 任务计划不收集 stderr，本地服务出问题时会没有日志 |
| 17 | 默认端口 | 改为 3525 / 3526，dev 构建 3535 / 3536（§4.1） | 原来的 3425 和 magpie 相同，迁移期两者并存会冲突 |
| 18 | 桌面端技术验证 | 加工作包 W14，和 W0–W3 并行，列入完成标准（§1.1、§11） | 唯一的界面压在很新的 MyGo 和 Onevra 上，此前只编译过，没开过窗口 |
| 19 | 删除管理 header 时连带吊销 API Key | `admin-header remove` 加 `--revoke-keys`，`DELETE /admin-headers/{name}` 加 `revokeKeys=true`；默认不吊销，先吊销 key 再删组（§5.3、§8.2，architecture.md §4.3） | 删掉一组只撤销了管理面的访问，丢失的设备上 Agent 配置里的 key 仍然能用；有了 `owner`，可以一次清掉 |
| 20 | `owner` 记组 id | 管理 header 每组有随机的组 id，`add` 时生成，`rotate` 不变，不复用；key 的 `owner` 记组 id，界面按它现查组名（§4.4、§5.2、§8.2） | 记组名的话，删掉一组后再建同名的组会接管旧设备的 key，按名字清理时还会吊销它们 |
| 21 | 其他 | Gemini 的 `countTokens`（§7.1、G6）；用量汇总读内存聚合，桶取 15 分钟（§4.4）；`secret.key` 丢失或解密失败时的行为（§4.4）；`keys.json`、`admin-headers` 只回退到 `lastgood`（§4.3）；数据目录放本地文件系统、Docker 镜像用环境变量指定数据目录和控制 socket（§4.3、§5.4） | — |

## 13. 风险

| 风险 | 对策 |
| --- | --- |
| 协议转换的工作量失控（magpie 参考范围约 2.9 万行，大量厂商补丁） | 按 G1–G6 分步，每步都能单独验收；补丁只在遇到具体问题时加，并配测试 |
| 厂商关掉设备码（magpie 遇到过 ChatGPT 暂停接受 Codex 的设备码） | `paste` 是必备方式，`device` 只是可选补充（D35）；关闭时返回统一错误，提示改用 `paste` |
| Codex 的 OAuth 参数（client id、scope、回调地址）和 magpie 快照时不同 | W12 开工时先实测（§9.5）；`pkg/plugin` 在 v0 阶段本来就不承诺兼容 |
| M1 定下的管理 API 不符合桌面端（M2）的实际需要 | `apiVersion` 在 M2 结束前保持 `0.x`（§8.4）；`pkg/client` 在 M1 就写好，桌面端开发时可以直接用并反馈问题 |
| Windows 上的文件行为 | `steady`、`lastgood` 原样移植，CI 在 Windows 上跑测试 |
| Windows 上的 AF_UNIX 控制 socket 和 Unix 上表现不一致 | W3 在 Windows CI 上测；不行就换命名管道，只影响 `internal/daemon/control` |
| 桌面端做不出来：MyGo 才两个多月，Onevra 自称 experimental 且只有一个主要维护者，而 D4、D6 去掉了 Web UI 和 CLI 这两条退路 | W14 和 W0–W3 并行，在三个平台上验证窗口、输入法、钥匙串、托盘、服务安装；不通过就在 M2 开工前重新评估 D5。管理 API 是普通的 REST + JSON，换界面技术不影响 Daemon |
| 推理状态跨协议带不回去，多轮工具调用被上游拒绝 | IR 在 G2 就留好不透明字段（§7.8）；矩阵覆盖多轮往返；带不回时降级而不是报错 |
| Go 1.27.3 的要求让部分贡献者的环境跟不上 | CI 和文档写明版本；`pkg/plugin` 单独声明较低的版本，插件作者不受影响 |
