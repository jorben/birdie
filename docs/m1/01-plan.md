# M1 实施计划：Daemon

> 状态：已评审（2026-12-05），可以开工。
> 依据：[../architecture.md](../architecture.md)（决策编号 D1–D33 同该文 §0）、[../magpie/10-migration-notes.md](../magpie/10-migration-notes.md)（迁移清单）。本文只把 M1 细化到可以开工的程度，不改动架构结论；和架构文档冲突时以架构文档为准，并回头修正本文。
> 评审时确认的事项汇总在 §12。

## 1. 目标与范围

### 1.1 完成标准（architecture.md §8）

1. 手动配置 Agent 后能用：把网关地址和 API Key 写进 Claude Code、Codex 等 Agent 的配置，能正常对话，包括流式输出和工具调用。
2. 用 curl 加管理 header 能完成所有管理操作。
3. `birdie-build` 能编进 Codex 插件原型，并完成一次新授权和一次对话。

### 1.2 做什么

| 范围 | 内容 |
| --- | --- |
| 仓库 | 主 module、独立的 `pkg/plugin` module、`go.work`、CI、依赖规则测试 |
| 推理面 | Chat Completions、Responses（只做 HTTP）、Anthropic Messages（含 `count_tokens`）、Gemini、`/v1/models`；协议转换；候选、回退、冷却、亲和、并发；路由组和 `auto/<model>`；流式心跳 |
| 上游 | 只有 API Key 类 provider，加 13 个预设；模型目录 |
| 用量 | 账本和计价，汇总 API |
| 管理面 | `/api/v1/*` 全部资源、SSE 事件流 |
| 认证 | 多组管理 header；API Key（幂等签发） |
| 运维 | `birdied serve / admin-header / plugins / version` |
| 插件 | `pkg/plugin` v0、插件宿主、按模块路径确认、`pkg/birdied.Main()`、`birdie-build`；私有的 Codex 插件原型 |

### 1.3 不做什么

| 不做 | 放到 |
| --- | --- |
| 桌面端、本地服务安装、`runtime.json` 以外的桌面集成 | M2 |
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
| 日志 | `log/slog`，默认输出到 stderr，由 systemd、launchd 或 Docker 收集；不自己写日志文件 |
| 第三方依赖 | 尽量少。已知需要：`fsnotify`（`filememo`）、`yaml.v3`（M2 的 `pkg/edit` 才用）。HTTP 路由用标准库 `net/http` 的模式匹配，不引入框架 |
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
│   │   ├── steady/ lastgood/ filelock/ filememo/ lazyre/ stall/ beat/ testenv/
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
| `--listen` | `BIRDIE_LISTEN` | `127.0.0.1:3425` | 推理面（D14、D15） |
| `--admin-listen` | `BIRDIE_ADMIN_LISTEN` | `127.0.0.1:3426` | 管理面 |
| `--data-dir` | `BIRDIE_DATA_DIR` | macOS / Linux：`$XDG_CONFIG_HOME/birdie`，未设置时 `~/.config/birdie`；Windows：`%APPDATA%\birdie` | |
| `--cache-dir` | `BIRDIE_CACHE_DIR` | `<data-dir>/cache` | 模型目录缓存等可以重新下载的文件 |
| `--public-url` | `BIRDIE_PUBLIC_URL` | 空，此时 `inferenceURL` 返回监听地址 | §4.1 |
| `--admin-header` | `BIRDIE_ADMIN_HEADER` | 空 | 一组 `Name: value`，明文不落盘（§4.3） |
| — | `BIRDIE_TRUSTED_PLUGINS` | 空 | `module@version ...`，版本可写 `*`（D26） |
| `--log-level` | `BIRDIE_LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |
| — | `HTTPS_PROXY`、`HTTP_PROXY`、`ALL_PROXY`、`NO_PROXY` | — | 出站代理（D13）；前两个都没有时读 `ALL_PROXY` |

`--cache-dir` 默认放在数据目录下，而不是系统缓存目录：Docker 只挂一个 `/data` 卷就够了，本地也少一个要清理的位置。

### 4.2 数据目录布局

```
<data-dir>/
├── birdied.lock          # filelock：同一数据目录只能有一个 Daemon；运维子命令改文件时也拿这把锁
├── runtime.json          # 每次启动写入：实际监听地址、pid、版本、启动时间
├── secret.key            # 0600，32 字节随机数，用来加密凭证字段（§4.4）
├── admin-headers         # 0600，多组管理 header，只存哈希
├── keys.json             # 0600，推理面 API Key，只存哈希
├── providers.json        # 0600，provider 和它们的 key（key 字段加密）
├── groups.json           # 路由组
├── plugins.json          # 插件的启用状态和确认记录
├── accounts.json         # 0600，订阅账号（凭证字段加密）
├── settings.json         # 实例级设置（少量）
├── state/
│   ├── rests.json        # 冷却状态
│   └── affinity.json     # 亲和记录
├── usage/
│   └── 2026-12.jsonl     # 用量账本，按月分文件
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
- 并发：进程内每个文件一把锁；跨进程（运维子命令和运行中的 Daemon）用 `birdied.lock`。运维子命令只改 `admin-headers` 和 `plugins.json`，Daemon 用 `filememo` 监视这两个文件，变化后几秒内重新加载。
- `state/` 下的运行状态允许丢失：读失败时记日志、当作空，不阻止启动。这是唯一的例外。
- `usage/*.jsonl` 只追加，每行一条记录；启动时如果最后一行不完整（写到一半断电）就截掉。

### 4.4 文件格式要点

只列关键字段，完整定义以 `internal/daemon/store` 的 Go 类型为准。

**`runtime.json`**

```json
{"version":1,"pid":4242,"birdieVersion":"0.1.0","apiVersion":"0.1",
 "listen":"127.0.0.1:3425","adminListen":"127.0.0.1:3426","startedAt":"2026-12-05T10:00:00Z"}
```

监听地址写实际绑定的地址（参数里写 `:0` 时是系统分配的端口），e2e 测试也靠它找端口。

**`admin-headers`**：每行一组，字段用制表符分隔，`#` 开头是注释。

```
# name	header	sha256	createdAt
laptop	X-Birdie-Admin-Key	sha256:9f86d0…	2026-12-05T10:00:00Z
```

值是 32 字节随机数的 base64url，熵足够，所以直接用 SHA-256，不用慢哈希。

**`keys.json`**：`id`、`name`（如 `macbook/claude-code`）、`prefix`（明文前 8 位，用于界面和日志）、`hash`、`models`（允许的模型，空表示全部）、`createdAt`。key 的格式是 `bk-` 加 43 个 base64url 字符。

**`providers.json`**：见 §6.1。

**凭证加密**：provider 的 key 和订阅账号的凭证都以 `enc:v1:<base64>` 的形式存储，用 `secret.key` 做 AES-256-GCM。和 architecture.md §5.6 说的一样，这层加密只防备份、同步盘、误传时文件单独泄露，不是访问控制。provider 的 key 和订阅凭证用同一套机制加密（§12 第 2 条）。

**`plugins.json`**：`enabled`（启用的插件 id 列表）；`confirmed`：每个 id 一条，记录确认时的模块路径、版本、确认方式（`desktop` / `cli`）和时间（D26）。`BIRDIE_TRUSTED_PLUGINS` 只在内存里生效，不写进这个文件。

## 5. 认证

### 5.1 管理 header（D17）

- 来源：`admin-headers` 文件里的各组，加上 `--admin-header` / `BIRDIE_ADMIN_HEADER` 的一组（名字固定为 `env`）。
- 校验：遍历各组，header 名不区分大小写，值的哈希做常量时间比较，任意一组匹配即通过。不匹配一律 `401`，响应不说明原因。
- 一组都没有时：管理面一律 `401`，启动日志提示运行 `birdied admin-header add <设备名>`。
- 请求上下文里记下是哪一组通过的（组名），用于日志和“当前设备”的显示。
- 日志、错误信息里只出现组名，不出现 header 的值（D16）。

### 5.2 API Key（D18）

- 读取位置，按顺序：`Authorization: Bearer`、`x-api-key`、`x-goog-api-key`、查询参数 `key`。
- 校验通过后，请求上下文里带上 key 的 id 和名字，用于用量记录和模型限制。
- 模型限制：请求的模型不在 key 的 `models` 里时返回 `403`，错误形状按请求的协议。
- 本地实例也要 key，没有 loopback 例外。
- 日志和请求记录里去掉查询参数 `key`。

### 5.3 运维子命令

| 命令 | 行为 |
| --- | --- |
| `birdied admin-header list` | 列出组名、header 名、创建时间，不显示值 |
| `birdied admin-header add <name> [--header <Name>]` | 生成一组，明文只输出到 stdout 这一次；同名已存在时报错 |
| `birdied admin-header rotate <name>` | 只换这一组，旧值立即失效 |
| `birdied admin-header remove <name>` | 删掉这一组 |
| `birdied plugins list` | 列出编进来的插件：id、模块路径、版本、校验和、确认状态 |
| `birdied plugins confirm <module>@<version>` | 确认插件（D26）；模块或版本和二进制里的不一致时报错 |
| `birdied version` | 版本、`apiVersion`、`build`（`official` / `custom`）和插件列表 |

这些命令都带 `--data-dir`，改文件时持 `birdied.lock`，Daemon 在运行也可以执行。`add`、`rotate` 的输出格式固定为一行 `Name: value`，方便桌面端（M2）和脚本解析；加 `--json` 时输出 JSON。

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
| `models` | 模型列表：从厂商 `/models` 发现的，加上用户手动添加的；每个模型可以禁用 |
| `routing` | key 之间的顺序策略：`order`（默认）/ `rotate` / `smart` |
| `maxConcurrency`、`queueLimit`、`queueWait` | 每个 key 的并发和排队上限 |
| `headers`、`extraBody` | 每个请求额外带的 header 和请求体字段 |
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
| `POST /v1beta/models/{model}:generateContent`、`:streamGenerateContent` | Gemini |
| `GET /v1/models`、`/v1/models/{id}` | OpenAI 形状的模型列表；带 `anthropic-version` 头时返回 Anthropic 形状 |
| `GET /v1beta/models` | Gemini 形状的模型列表 |

和 magpie 一样，以上路径同时接受不带 `/v1` 的写法（部分客户端把 base URL 写成不带版本号的形式）。`/api/*` 在推理端口上一律 `404`。

### 7.2 模型名

| 写法 | 含义 |
| --- | --- |
| `<provider>/<model>` | 某个 provider 的模型，例如 `deepseek/deepseek-v4-pro` |
| `<plugin-id>/<model>` | 插件账号的模型，例如 `codex/gpt-5.5`；同一插件的多个账号是同一 provider 下的多个候选 |
| `group/<id>` | 路由组 |
| `auto/<model>` | 自动发现组：两个以上 provider 都有的同一模型 |
| 以上任一 + `:<effort>` | 推理档位后缀：`none` / `low` / `medium` / `high`（`off` 等同 `none`） |

不认识的模型名返回 `404 model_not_found`，错误形状按请求的协议。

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
| G1 透传 | 单 provider、单 key；四种协议同协议原样转发（含流式）；`/v1/models` | 用 curl 和真实的 Claude Code（指向 Anthropic 协议的 provider）完成一次带工具调用的对话 |
| G2 IR 与 Chat ↔ Anthropic | 从 magpie `ir.go` 参考改造 IR（`Request`、`Message`、`Part`、`Tool`、`Event`、`Usage`）；`chat.go`、`anthropic.go` 的 parse / render；先非流式再流式；工具调用、推理内容 | Claude Code 用 Anthropic 协议访问只有 Chat 协议的 provider（如 DeepSeek 的 Chat 端点），完成多轮工具调用 |
| G3 Responses 与 Gemini | `responses.go`、`gemini.go`；推理档位映射（`effort_*`、`reasoning_*`、`thinking_*` 只取通用部分） | Codex（Responses 协议）访问 Chat 协议的 provider；Gemini CLI 访问 Anthropic 协议的 provider |
| G4 候选与回退 | 多 key 候选；`holdWriter`（确认上游正常前不向客户端写）；失败分类和冷却阶梯（30m → 2h → 8h → 1d → 3d → 1w），写 `state/rests.json`；请求体停滞检测和 HTTP/2 ping | 用假上游模拟 429、5xx、超时、中途断流，验证切换和冷却 |
| G5 路由组与策略 | 路由组、`auto/<model>`；`routes` 包（`order`、`rotate`、Smart 中与额度无关的部分）；亲和（`state/affinity.json`） | 组内成员按策略轮换；同一会话粘在同一个 key 上 |
| G6 并发与周边 | 每个 key 的并发和排队、patience；流式心跳和代理相关的 header（D16）；`count_tokens`；路由 trace；`/api/v1/concurrency` 的进行中请求数 | 15 秒无输出时发心跳；`count_tokens` 在 provider 不支持时返回估算值 |

### 7.5 协议转换的测试矩阵

用假上游（`httptest.Server`，回放录好的响应）测四种客户端协议 × 四种上游协议，每个组合覆盖：

- 非流式、流式；
- 纯文本、工具调用（单个、并行多个）、工具结果回传；
- 推理内容（有推理的模型）；
- 用量字段（输入、输出、缓存读写、推理 token）；
- 上游错误（400、401、429、500、中途断流）转成客户端协议的错误形状。

请求和响应用 golden 文件保存。magpie 的测试 fixture 是 MIT 许可，可以参考或移植，保留来源说明。

### 7.6 流式经反向代理（D16）

- 流式响应带 `X-Accel-Buffering: no`、`Cache-Control: no-cache`，每个事件写完立即 flush。
- 开始输出后，上游超过 15 秒没有新内容时发心跳：Chat、Responses、Gemini 发 SSE 注释 `: ping`，Anthropic 发 `event: ping`。还没开始输出时不发。
- 管理面的 `/api/v1/events` 同样处理。

## 8. 管理 API v1

### 8.1 约定

- 只在管理端口提供，前缀 `/api/v1`；契约是 `pkg/api` 里的 Go 类型（architecture.md §4.2）。
- 请求和响应都是 JSON，字段用 camelCase，时间用 RFC 3339。
- 错误统一为 `{"error":{"code":"…","message":"…"}}`，`code` 是稳定的字符串，桌面端按它处理；`message` 给人看。
- **并发修改**：一个实例可以被多台设备同时管理（D8）。可修改的资源都带 `revision`，`PUT` 时必须带上读到的 `revision`，和当前值不一致时返回 `409 revision_conflict`，由客户端重新读取后再改。
- 列表接口一次返回全部，用量明细除外（用游标分页）。
- 响应里永远不出现凭证原文：provider 的 key 只返回 `id`、`name` 和末尾 4 位。

### 8.2 接口清单

| 资源 | 方法和路径 | 说明 |
| --- | --- | --- |
| 实例信息 | `GET /info` | `version`、`apiVersion`、`capabilities`、`instanceId`、`hostname`、`inferenceURL`、`build`（`official` / `custom`）、`plugins`（模块路径、版本、校验和，取自 BuildInfo）、当前请求用的管理 header 组名 |
| 事件 | `GET /events` | SSE，事件类型见 §8.3 |
| 管理 header | `GET /admin-headers` | 组名、header 名、创建时间 |
| | `POST /admin-headers` | `{name, header?}`，响应里返回明文，只这一次 |
| | `POST /admin-headers/{name}/rotate` | 响应里返回新明文 |
| | `DELETE /admin-headers/{name}` | 不能删除当前请求自己用的那一组，避免把自己锁在外面 |
| API Key | `GET /keys` | |
| | `POST /keys` | `{name, models?, replace?}`；`replace: true` 时在同一事务里吊销同名的旧 key 再签新的；响应里返回明文，只这一次 |
| | `DELETE /keys/{id}` | |
| 预设 | `GET /presets` | |
| Provider | `GET /providers`、`POST /providers` | |
| | `GET /providers/{id}`、`PUT /providers/{id}`、`DELETE /providers/{id}` | 删除前如果有路由组引用它，返回 `409` 并列出这些组 |
| | `POST /providers/{id}/test` | §6.4 |
| | `POST /providers/{id}/models/refresh` | 立即从厂商拉取模型列表 |
| 路由组 | `GET /groups`、`POST /groups`、`GET/PUT/DELETE /groups/{id}` | 自动发现组 `auto/*` 只读，出现在 `GET /groups` 里，带 `auto: true` |
| 模型 | `GET /models` | §6.3 |
| 路由 | `GET /routes?limit=` | 最近的路由 trace，内存里保留最近 1,000 条 |
| | `GET /rests`、`DELETE /rests/{key}` | 查看和清除冷却 |
| | `GET /concurrency` | 进行中的请求数，桌面端升级本地 Daemon 时据此等空闲（D32） |
| 用量 | `GET /usage/summary?from=&to=&by=` | 按天、模型、provider、key 汇总的 token 和花费；`by` 可以组合 |
| | `GET /usage/records?from=&to=&cursor=&limit=` | 明细，游标分页 |
| 插件 | `GET /plugins` | 每个编进来的插件：id、模块路径、版本、校验和、启用状态、确认状态、界面声明（`decl`，§9.4） |
| | `PUT /plugins/{id}` | `{enabled?, confirm?: {module, version}}`；确认时模块和版本必须和正在运行的一致（D26） |
| 订阅账号 | `GET /accounts` | 插件、显示名、状态（`ready` / `needs-reauth` / `error` …），不含凭证 |
| | `POST /accounts/authorize` | `{plugin, method}`，返回 `{authId, url, mode, userCode?, loopback?, instructions}`（architecture.md §5.2） |
| | `POST /accounts/authorize/{authId}/code` | 交回授权码 |
| | `DELETE /accounts/authorize/{authId}` | 取消授权流程 |
| | `PUT /accounts/{id}/settings` | 按插件声明的 schema 校验 |
| | `DELETE /accounts/{id}` | |
| 设置 | `GET /settings`、`PUT /settings` | 实例级设置，M1 只有少数几项（如用量保留月数） |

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

M1 和 M2 期间桌面端还在开发，管理 API 肯定会改，所以这段时间 `apiVersion` 用 `0.x`，不承诺兼容；M2 发布时定为 `1.0`，之后按 architecture.md §4.2 的兼容策略执行（§12 第 3 条，architecture.md §4.2 已同步写明这个开发期例外）。

## 9. 插件宿主与构建

### 9.1 `pkg/plugin` v0

按 architecture.md §2.4 的接口草案实现：`Factory`、`Register`、`Host`、`Plugin`、可选接口 `Quoter`，统一的错误类型（`ErrUnauthorized`、需要重新授权、额度用完、厂商拒绝）。`SessionAware` 在 M1 不定义。

`pkg/plugin/decl` 放界面声明类型：授权方式（`device` / `code` / `loopback`）、设置项 schema、`Quota`、`Progress`、错误码。

`pkg/plugin/plugintest` 在 M1 只放一个最小骨架：假的厂商服务器，加“授权 → 列模型 → 一次流式请求”这一条用例，供 Codex 原型使用。完整的一致性测试在 M3。

### 9.2 宿主（`internal/daemon/account`）

| 职责 | 做法 |
| --- | --- |
| 注册 | `Register` 时用 `runtime.Caller` 取调用者的包路径，按最长前缀匹配 BuildInfo 里的模块，记下“id → 模块路径”；两个模块注册同一个 id 时启动失败并列出两者（D24） |
| 确认 | 新模块是 `unconfirmed`，不加载账号、不列模型，请求返回 `plugin_unconfirmed`；同一模块换版本照常服务，启动日志打印版本变化（D26） |
| 启用 | `plugins.json` 的 `enabled`；关掉后账号保留，模型不列出，请求返回 `404` |
| id 冲突 | 插件 id 和已有 provider 的 id 相同时（例如换了二进制后新编进来的插件），provider 照常服务；插件的账号停用，模型不列出，`GET /plugins` 和启动日志里报 `plugin_id_conflict`。用户把 provider 改名后，插件自动恢复 |
| 凭证 | 由宿主保存（`accounts.json`，加密）；插件不自己落盘 |
| 刷新 | 同一账号的 `Refresh` 串行执行（single-flight）；新凭证原子写盘之后才给后续请求用 |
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
  - 开发期间 `--birdie` 可以指向本地主仓库路径，方便在发版前联调。

### 9.4 Codex 插件原型（私有，不发布）

- 独立的私有仓库，只依赖 `pkg/plugin`。
- 只做 M1 完成标准需要的部分：新授权（先实现一种方式）、列模型、一次对话（Responses 形状，流式）。刷新先做最简单的版本，用来验证宿主的串行刷新。
- 开工前先核实 Codex 的登录方式：设备码登录的接口和参数、本机回调的端口和路径、token 的有效期和刷新方式。核实结果写进 `docs/m1/` 下的一份笔记，作为 M3 正式插件的输入。
- 参考 magpie 的 `provider/codex_*.go`、`provider/signin*.go`、`gateway/codex_*.go`，去掉读 `~/.codex/auth.json` 等所有读本机凭证的代码（D20）。
- **目的是检验接口**：把原型实现过程中发现的 `pkg/plugin` 接口问题记下来，在 M1 结束前改进接口。

## 10. 测试策略

| 层次 | 做法 |
| --- | --- |
| 单元测试 | 每个包自己的测试；文件相关的测试用 `testenv` 把 HOME、XDG、APPDATA 指向临时目录，绝不碰真实的用户目录 |
| 协议转换 | §7.5 的矩阵 + golden 文件 |
| 路由 | 假上游模拟各种失败；冷却阶梯和策略用可控的时钟测试 |
| 管理 API | 用 `pkg/client` 调用，每个接口至少覆盖成功、`401`、参数错误、`409` |
| e2e | `test/e2e`：编译并启动真实的 `birdied`（`--listen 127.0.0.1:0`，从 `runtime.json` 读端口），加假上游，走完整流程：生成管理 header → 添加 provider → 签发 key → 四种协议各发一次请求 → 查用量 |
| 插件 | `test/e2e` 里用一个测试专用的假插件（放在 `test/` 下的独立 module），经 `birdie-build` 编进去，验证注册、确认、授权、请求、panic 隔离 |
| 真实 Agent | 每个 G 步骤完成后，手动用 Claude Code、Codex、Gemini CLI、OpenCode 各验证一次；步骤记在 `docs/m1/` 的验收笔记里 |

## 11. 工作分解

| # | 工作包 | 依赖 | 主要产出 | 验收 |
| --- | --- | --- | --- | --- |
| W0 | 骨架与 CI | — | §3 的目录、`go.mod`、`go.work`、依赖规则测试、CI | 空骨架上 CI 全绿；故意加一条违规 import，依赖测试能报出来 |
| W1 | 共享工具与存储 | W0 | `internal/x/*` 移植、`atomicfile`、`config`、`store`、`birdied.lock`、`runtime.json` | 读失败不当作空的测试；Windows 上 rename 竞态测试通过 |
| W2 | 认证与运维子命令 | W1 | `auth`、`birdied admin-header`、`birdied version` | 子命令在 Daemon 运行时修改，Daemon 几秒内生效 |
| W3 | 管理 API 框架 | W2 | 两个 `http.Server`、`/info`、`/events`、`/admin-headers`、`/keys`、`pkg/api`、`pkg/client` | 用 curl 完成管理 header 和 key 的全部操作 |
| W4 | Provider 与模型 | W3 | `provider`、预设、`catalog`、`/providers`、`/presets`、`/models`、测试连接 | 用 curl 从预设添加 provider，自动拉到模型列表 |
| W5 | 推理面 G1–G3 | W4 | 协议路由、IR、四种协议的转换 | §7.4 G1–G3 的验收 + §7.5 的矩阵 |
| W6 | 路由 G4–G6 | W5 | 候选、回退、冷却、策略、亲和、并发、心跳、trace | §7.4 G4–G6 的验收 |
| W7 | 路由组 | W6 | `group`、`auto/<model>`、`/groups` | 组和自动发现组都能路由 |
| W8 | 用量 | W5 | `usage` 账本、计价、`/usage/*`、SSE `usage` 事件 | 每个请求一条记录，花费按目录价格计算，探测请求不计费 |
| W9 | 插件宿主 | W6 | `pkg/plugin` v0、`account`、`/plugins`、`/accounts`、`birdied plugins` | 假插件完成注册、确认（三种方式）、授权、请求、panic 隔离 |
| W10 | 构建工具 | W9 | `pkg/birdied.Main()`、`birdie-build` | 用 `birdie-build` 编进假插件；`go version -m` 里能看到插件模块；纯净版里没有 |
| W11 | Codex 原型 | W10 | 私有仓库、登录方式核实笔记、接口问题清单 | M1 完成标准第 3 条 |
| W12 | 收尾 | 全部 | e2e 全流程、子系统设计文档、`THIRD_PARTY_NOTICES`、M1 验收笔记 | §1.1 三条完成标准全部通过 |

可以并行的部分：

```
W0 → W1 → W2 → W3 → W4 → W5 → W6 → W7
                              ├──→ W8
                              └──→ W9 → W10 → W11
W12 在最后
```

- W8（用量）在 W5 之后就能开始，和 W6 并行。
- W9 的 `pkg/plugin` 接口和 `decl` 不依赖推理面，可以在 W3 之后提前写；接入路由要等 W6。
- Codex 登录方式的核实（W11 的第一步）不依赖任何代码，可以随时做，越早越好。

## 12. 评审确认的事项（2026-12-05）

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 1 | module 路径 | `github.com/jorben/birdie`，插件接口是 `github.com/jorben/birdie/pkg/plugin`；architecture.md 里主仓库的示例路径已同步替换 | 插件仓库的 `go.mod` 会依赖这个路径，越早定下越省事 |
| 2 | provider 的 key 是否加密存储 | 加密，和订阅凭证同一套机制（§4.4） | 代价很小，备份和同步盘泄露时多一层保护 |
| 3 | `apiVersion` | M1–M2 期间用 `0.x`，不承诺兼容；M2 发布时定为 `1.0`（§8.4）；architecture.md §4.2 已同步 | 桌面端开发期间管理 API 肯定会改 |
| 4 | 用量账本的文件 | 按月分文件（`usage/2026-12.jsonl`），不用 magpie 的单个 `usage.jsonl`（§4.2） | 按月清理简单，汇总时只需读相关月份 |
| 5 | 插件 id 和 provider id | 共用一个命名空间（§6.1、§7.2）；冲突时插件的账号停用并报 `plugin_id_conflict`，provider 改名后恢复（§9.2） | 两者都是模型名的前缀，必须唯一 |

## 13. 风险

| 风险 | 对策 |
| --- | --- |
| 协议转换的工作量失控（magpie 参考范围约 2.9 万行，大量厂商补丁） | 按 G1–G6 分步，每步都能单独验收；补丁只在遇到具体问题时加，并配测试 |
| Codex 登录方式和预想的不一致，导致 `pkg/plugin` 的授权接口要改 | 尽早核实；`pkg/plugin` 在 v0 阶段本来就不承诺兼容 |
| M1 定下的管理 API 不符合桌面端（M2）的实际需要 | `apiVersion` 在 M2 结束前保持 `0.x`（§8.4）；`pkg/client` 在 M1 就写好，桌面端开发时可以直接用并反馈问题 |
| Windows 上的文件行为 | `steady`、`lastgood` 原样移植，CI 在 Windows 上跑测试 |
| Go 1.27.3 的要求让部分贡献者的环境跟不上 | CI 和文档写明版本；`pkg/plugin` 单独声明较低的版本，插件作者不受影响 |
