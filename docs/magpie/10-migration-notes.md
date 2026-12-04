# 10 · 迁移清单

> 依据：[../architecture.md](../architecture.md) 的当前结论（决策编号同该文 §0）。magpie 分析文档 03–08 各篇末尾的初版判断，以及 [09-package-index.md](09-package-index.md) 的包索引，都以本文为准。
> 行数都是 magpie 快照 `d953890` 的非测试 Go 代码行数，表示**参考范围**的大小，不是 birdie 的工作量估计。

## 1. 三种处理方式

| 方式 | 含义 |
| --- | --- |
| **移植** | 代码基本照搬：改 import 路径，删掉用不上的分支，保留 MIT 版权声明。只适用于边界清楚、依赖少的小包 |
| **参考改造** | 读 magpie 的代码和设计文档（`docs/subsystems/*.md`），按 birdie 的边界**重写**。不整文件复制，避免把长尾分支一起带过来 |
| **舍弃** | 不迁，也不作为主要参考 |

## 2. 与初版判断的差异

03–08 各篇末尾保留了初版判断，下表说明本文为什么和它们不同。

| 初版建议 | 现在 | 依据 |
| --- | --- | --- |
| 第一期只做 CLI + 无头 serve | Daemon + MyGo 原生桌面端；不做客户端 CLI | D1、D5、D6 |
| agent-core 进核心 | Agent 接入只在桌面端，Daemon 不碰 Agent | D2 |
| `pluginrt` + 扩展点优先移植 | **不移植 pluginrt**；扩展点用主仓库内部的 Go 接口；订阅插件用 Caddy 式外部仓库 + 构建工具，插件只依赖独立的 `pkg/plugin` 模块 | D21、D22、D23 |
| JS 中间件（moejs）可选迁移 | 舍弃，birdie 不提供 JS 扩展 | D22 |
| 订阅桥不迁 | Codex（M3）、Claude（M4）以**社区插件**形式在独立仓库实现，参考 magpie 改造；官方产物不含插件 | D19、D21、D29、D25 |
| 订阅账号从 Agent 登录信息发现、导入 | 只做新授权，桌面端不读任何凭证 | D20 |
| GUI 二期再迁 | GUI 代码全部舍弃，只参考页面和交互，用 MyGo + Onevra 重写 | D4、D5 |
| `netproxy` 简化、`mtls` 可选 | Daemon 不处理网络：不做 TLS/mTLS、不检测系统代理和出口地区 | D13 |
| 网关 key（`access`）简化迁移 | 推理面 API Key 和管理面的多组管理 header 都只存哈希，两个端口分开 | D14、D17、D18 |
| `handoff` 可选 | 舍弃，升级时等空闲再重启 | D32 |
| 远程 magpie 后置 | 舍弃，由“桌面端管理多个实例 + Agent 选任意实例的模型”取代 | D7、D9 |


## 3. Daemon（主仓库 `internal/daemon`、`pkg/`）

### 3.1 移植

| magpie 包 | 行数 | birdie 位置 | 说明 |
| --- | ---: | --- | --- |
| `lastgood` | 333 | `internal/daemon/store` | 保留上一份好的状态文件，防止写坏后读成空 |
| `steady` | 236 | 同上 | Windows 上 rename 竞态的处理（本地 Daemon 要跑 Windows） |
| `filelock` | 139 | 同上 | 跨进程文件锁。单 Daemon 进程下作用变小，但防止误启两个实例写同一数据目录仍有用；`birdied admin-header`、`birdied plugins confirm` 在 Daemon 运行时改数据文件，也靠它和 Daemon 互斥（D17、D26） |
| `filememo` | 491 | 同上 | 按文件变化缓存解析结果（依赖 fsnotify）；Daemon 监视 `admin-headers` 文件、变化后重新加载可以用它（D17） |
| `lazyre` | 124 | 内部工具包 | 延迟编译正则 |
| `netguard` | 124 | `internal/daemon/gateway` | 下载外部 URL 时的地址规则（防 SSRF），自定义 provider 的地址和图片下载要用 |
| `stall` | 66 | 同上 | 下载停滞检测（模型目录、插件下载 Claude Code 都会用） |
| `beat` | 21 | 内部工具包 | 周期任务对齐唤醒 |
| `catalog` | 6,862 | `internal/daemon/catalog` | models.dev 模型目录 + 内置兜底。去掉读 OpenCode 缓存和 Codex 模型缓存的部分（那是读 Agent 的文件，违反 D2）；缓存目录由参数传入，不再依赖 `appdir` |
| `gwmw` 的接口部分 | 327 | `internal/daemon/gateway` | `Masker`、`Agent` 中间件接口及其失败策略（Masker fail-closed）。先移植接口，实现等后置的脱敏功能 |
| `sigv4` | 133 | `internal/daemon/provider` | 需要 Amazon Bedrock 预设时再移植 |
| `testenv`（精简） | 999 | 测试辅助 | 保留 HOME/XDG/APPDATA 指向临时目录；去掉 Agent 环境变量清理和钥匙串替身（Daemon 用不到） |

### 3.2 参考改造

| 模块 | magpie 参考来源 | 参考规模 | birdie 位置 | 保留 | 去掉 / 改动 |
| --- | --- | ---: | --- | --- | --- |
| **协议 IR 与转换** | `gateway/ir.go`、`chat.go`、`anthropic*.go`、`responses.go`、`gemini.go`、`sse*.go`、`stream_off.go`、`fastjson.go`、`thinking_*`、`reasoning_*`、`effort_*` | 合计约 2.9 万行（含下一行的路由文件） | `internal/daemon/gateway` | IR 思路（parse → IR → render）、同协议原样转发、流式转换、工具调用和推理内容、fastjson 懒解析 | 厂商怪癖补丁先不带，遇到再加并配测试；Ollama 兼容接口、`/v1/decisions`、生图/视频/语音/实时接口后置或不做 |
| **路由与回退** | `fallback.go`（`plan`、`planGroup`）、`routing.go`（`failure`、冷却阶梯）、`affinity.go`、`patience.go`、`concurrency.go`、`cap_*.go`、`rest_store.go`、`holdWriter` | 同上 | `internal/daemon/gateway` | 候选规划、未输出前回退、冷却阶梯和 `rests.json`、亲和（`affinity.json`）、并发与排队上限、patience、额度窗口封顶 | 意图分类器、规则（文件夹/时间/条件/暂停）、sealed task、各 Agent 的子 Agent 模型替换、Claude Desktop 替身、Codex follow 等全部不带 |
| **路由策略** | `internal/routes` | 1,286 | `internal/daemon/gateway/routes` | `Strategy`/`Seat` 接口、`Apply` 的 fail-open、Smart | 解除 `routes → provider` 依赖（Seat 自带所需字段）；第一期只做 Smart、order、rotate，其余按需；只在主仓库内部注册，不对插件开放（D22） |
| **上游转发** | `forwardOnce`、`upstream_transport.go`、`upstream_stall.go`、`upstream_said.go` | 同上 | 同上 | 请求体停滞检测与重试顺序、HTTP/2 ping、按 provider 的 header / extraBody | 每账号代理、`MagpieUserAgent` 等长尾开关；出站代理只认 `HTTPS_PROXY` 等环境变量和 provider 配置（D13） |
| **流式经代理** | —（magpie 只在 Claude 桥里有类似 keepalive） | — | 同上 | — | 新写：`X-Accel-Buffering: no`、开始输出后 15 秒心跳、日志脱敏（D16） |
| **Provider** | `provider/provider.go`、`keys.go`、`presets.go`、`models.go`、`test.go` | 约 1.2 万行 | `internal/daemon/provider` | 每协议端点、多 key、fallback、并发、headers、extraBody、价格倍率；厂商 `/models` + 模型目录补全；编辑器里的“测试连接” | `Provider` 从 100 多个字段精简到十几个强类型字段；预设先做 10–15 个（Anthropic、OpenAI、Gemini、DeepSeek、Kimi、智谱、MiniMax、火山方舟、百炼、OpenRouter、Ollama、LM Studio、自定义兼容端点）；不读环境变量里的 key（沿用 magpie 原则） |
| **路由组** | `provider/group.go`、`routing.go` | 约 4,500 行 | `internal/daemon/group` | 成员、策略、亲和、嵌套（可后置）、自动发现组 `auto/<model>`（同一模型多 provider 自动成组，价值高） | 规则、分类器、意图、Review、绑定账号/key、按组脱敏、Template 等 |
| **额度与余额** | `provider/balance.go`、`quota*.go`、`window*.go` | 数千行 | `internal/daemon/provider` + `pkg/plugin/decl.Quota` | 订阅窗口的数据形状（插件实现可选接口 `Quoter` 时返回，D23）、自定义余额 URL 的解析思路 | 第一期 API Key provider 不做余额；签到、预热、额度历史、提醒推送后置 |
| **用量账本** | `internal/usage`、`usageapi`、`probelog` | 约 2.2 万行 | `internal/daemon/usage` | `usage.jsonl` 的记录字段、按目录价格计价、Observer 接口、汇总 API 的 JSON 形状、自发探测请求不计费 | 重写：magpie 的 `usage` 依赖 `plugin`、`sessions`、`provider`，耦合太重；去掉会话聚合、OTLP（后置）、人民币换算、自定义日界线 |
| **API Key（推理面）** | `internal/access`、`gateway/key_*.go`、`agentOf` 的取 key 逻辑 | 3,902 行（`access`）+ 网关部分 | `internal/daemon/auth` | sha256 存储、按 key 限定模型、各协议取 key 的位置（Bearer、`x-api-key`、`x-goog-api-key`、`?key=`） | 去掉 `magpie` 通用 token 和 `magpie-<agent>` token、loopback 免 key、MCP 权限、OIDC、加入页；新增按名字幂等签发（`<设备名>/<Agent>`，带 `replace: true` 时在同一事务里吊销同名旧 key）；日志和请求记录里去掉 `?key=` 参数（D16） |
| **管理 header（管理面）** | — | — | `internal/daemon/auth` | — | 新写（D17）：多组、只存哈希（`admin-headers` 文件）、常量时间比较；不自动生成、不在日志里打印，明文只出现在 `birdied admin-header add/rotate` 的标准输出或 `POST /api/v1/admin-headers` 的响应里；CLI 改文件时持 `filelock`，Daemon 监视文件变化后重新加载 |
| **插件宿主** | —（magpie 的 `pluginrt` 不迁，D22） | — | `pkg/plugin`（独立 module）+ `internal/daemon/account` | — | 新写（D26、D23、D24）：`Register(id, Factory)` 和 `Host`（数据目录、日志、HTTP client、设置、进度）；按账号串行刷新，新凭证原子落盘后再用，`ErrUnauthorized` 时刷新一次再重试；`recover` 插件的 panic；用 `runtime.Caller` + BuildInfo 把 id 绑定到模块，id 冲突时启动失败；按模块路径确认（未确认时返回 `plugin_unconfirmed`），支持桌面端、`birdied plugins confirm`、`BIRDIE_TRUSTED_PLUGINS` 三种确认方式 |
| **`birdie-build` 与 `build/Dockerfile`** | magpie 的 `Dockerfile`（只参考多阶段写法） | — | `cmd/birdie-build`、`build/` | — | 新写（D15、D30）：生成 `main.go`，再 `go mod tidy` + `go build`；参数 `--with`、`--accept-community-plugins`、`--out`；检查插件依赖图里没有主仓库模块、`pkg/plugin` 版本兼容；Dockerfile 校验 `BIRDIE_VERSION` 和 `build/VERSION` 一致，安装构建工具时去掉 `GOOS`/`GOARCH`，运行镜像用 `ENV` 监听 `0.0.0.0` |
| **管理 API** | `gui/api.go` 等的 `/api/*`（约 300 条路由）、网关的 `/v1/magpie/*`（quotas、usage、route、trace、concurrency、route events）、`settingsapi` | — | `internal/daemon/api` + `pkg/api` | 资源划分可参考；`settingsapi` 的“GUI 和 CLI 走同一个校验入口”模式；`concurrency` 用于升级时等空闲（D32）；路由事件流改成 SSE `/api/v1/events` | 只放到管理端口；契约是 `pkg/api` 的 Go 类型；`apiVersion` 改为 `主版本.次版本`，破坏兼容时新旧主版本并存一个周期（architecture.md §4.2） |
| **路由 trace** | `gateway/trace.go`、`route_events.go` | 约 1,650 行 | `internal/daemon/gateway` | 每次决策的候选、冷却、谁回答了，推给桌面端的路由页 | Prompt 分解（`inspectPrompt`）、上下文占用分析后置 |
| **数据目录** | `internal/appdir` | 2,684 | `internal/daemon/store` | `$XDG_CONFIG_HOME/birdie` 默认、`--data-dir` | 便携模式、各 Agent 目录定位全部去掉；新增启动时写 `runtime.json`（实际监听地址，供桌面端读取） |
| **原子写与读失败** | `provider.store`、`ErrUnreadable` 等模式 | — | `internal/daemon/store` | 临时文件 + fsync + rename、`.bak`、读失败返回错误而不是当作空 | — |

### 3.3 后置（M4 之后按需，届时再评估）

| 能力 | magpie 来源 | 说明 |
| --- | --- | --- |
| 规则脱敏 | `redact`（8,953）、`masking`、`maskrec` | 只取规则部分，挂在 `gwmw.Masker` 接口上；本地 PII 模型不做 |
| 网关 key 限额 | `budget`（1,023）、`gwbudget` | 需要时按 `usage.jsonl` 汇总的思路重写 |
| OTLP 导出 | `otlp`（1,112） | 作为内部 Observer 实现 |
| 联网搜索替身 | `gateway/search*.go`、`gwtool` | 给不能搜索的模型代为搜索 |
| embeddings / rerank 透传、Ollama 兼容接口 | `gateway/gateway.go` 的 `retrieve`、`ollama*.go` | 实现简单，有需求再加 |
| 经本地 Daemon 转发 | `provider/remote_magpie.go` 的思路 | D11：本地 Daemon 把远端实例当上游，解决单个 Agent 混用多个实例 |

## 4. 桌面端（主仓库 `internal/desktop`、`pkg/edit`）

### 4.1 移植

| magpie 包 | 行数 | birdie 位置 | 说明 |
| --- | ---: | --- | --- |
| `edit` | 4,933 | `pkg/edit` | 保格式编辑 JSON/JSONC/TOML/YAML，Agent 接入的基础，**原样保留价值最高**。`appdir.Gone` 那一处改成参数；magpie 用的是打过性能补丁的 yaml.v3（`third_party/yaml.v3`，补丁只改内存占用），birdie 直接用上游 `gopkg.in/yaml.v3` 或 `go.yaml.in/yaml/v3` |
| `dirent` | 984 | `internal/desktop/localhost` | 判断目录项（含链接），探测 Agent 配置目录时用 |
| `agentenv` + `testenv` | 1,213 | 测试辅助 | 测试里隔离 HOME 和各 Agent 的配置目录变量，测试不碰真实的 `~/.claude`、`~/.codex` |

### 4.2 参考改造

| 模块 | magpie 参考来源 | 参考规模 | birdie 位置 | 保留 | 去掉 / 改动 |
| --- | --- | ---: | --- | --- | --- |
| **Agent 抽象与生命周期** | `agent/agent.go`、`agents.go`、`applied.go`、`stash.go` | 约 4,900 行 | `internal/desktop/localhost` | `Agent`/`Field`、Connect / Pick / Drift / Disconnect、`stash.json` 还原、`applied.json` 漂移检测、只改自己写的键 | **每个 Agent 记录目标实例**（D9）；key 改成从目标实例签发的 API Key（名字是 `<设备名>/<Agent>`，幂等签发）；推理地址优先用本机为该实例填写的覆盖地址（D12）；切换实例时签发新 key、吊销旧 key（失败只提示，D10）；同一 Agent 的所有模型字段必须来自同一实例；去掉 `Join`（Codex 用 ChatGPT 登录时的接入方式）、Remote picks、插件 Agent、WSL 孪生 |
| **首批 4 个 Agent** | `agent/claude.go`（3,839）、`codex.go`（3,737）、`gemini.go`（288）、`opencode_*.go`（约 4,700） | 约 1.26 万行 | 同上 | 各自的配置文件位置、端点 / key / 模型字段的写法 | Claude Code：去掉 Claude Desktop、`claude-magpie` 启动器、多配置目录、子 Agent 模型、prompt cache / 压缩等高级字段（后置）；Codex：去掉 ChatGPT 登录接入、后台压缩、Ultra 档位等，先只写端点、key、模型和模型目录 |
| **Codex 模型目录** | `internal/codexcat` | 1,651 | `internal/desktop/localhost` | 给 Codex 写 `model_catalog_json`（上下文窗口、档位等） | 模型元数据改从目标实例的 `/api/v1/models` 读取，不再依赖本地 `catalog`/`settings` |
| **本地 Daemon 服务管理** | `internal/daemon`（launchd / systemd）、`autostart` | 1,891 | `internal/desktop/daemonctl` | 安装为用户级服务、状态以系统记录为准（不存在设置里） | 新增 Windows 任务计划；安装时处理端口冲突，执行 `birdied admin-header add` 并把明文存进钥匙串（D17）；从 `runtime.json` 读实际地址；只有低于最低支持版本才要求升级；升级时等空闲再重启（D32）；识别自定义构建，不用纯净版覆盖（D29） |
| **构建向导** | — | — | `internal/desktop/daemonctl` | — | 新写（D31）：检测 Docker；插件列表预填为当前实例的插件；展示安全提示后执行 `docker build --target bin`，用 `go version -m` 核对产物，再替换本地 `birdied`。没有 Docker 时给出可复制的命令 |
| **卸载** | `internal/uninstall` | 576 | `internal/desktop` | 先还原所有 Agent，再删除自己的文件 | 只处理本机 Agent 和本地 Daemon |
| **子进程** | `internal/proc` | 5,737 | `internal/desktop/localhost` | Windows 上运行命令不弹控制台窗口 | 只保留探测 Agent CLI 版本、执行 `birdied admin-header add`、构建向导运行 `docker build` 所需的最小部分 |
| **授权回调落地页** | `internal/signinpage` | 63 | `internal/desktop` | `loopback` 授权完成后浏览器看到的页面 | 文案和样式换成 birdie 的 |
| **页面与交互** | `internal/gui`（5.1 万行 Go + 15 MB 前端）、`docs/subsystems/gui-shell.md` | — | `internal/desktop/pages` | 页面划分（Agents、Providers、路由组、Routing、Usage、设置）、模型选择器、路由页的实时展示、Usage 的汇总视图，作为 MyGo 页面的交互参考 | 代码一行不迁：WebView + 原生 JS 换成 MyGo 原生 UI（D5）；新增实例列表（含代理认证和推理地址覆盖，D12）、当前实例切换器、跨实例模型选择器、插件页的社区插件标记和启用确认（D7、D9、D25） |

## 5. 社区插件（独立仓库，D22、D25）

两个插件都只依赖独立的 `pkg/plugin` 模块（D23）：用 `Register(id, Factory)` 注册，宿主能力（数据目录、日志、HTTP client、设置、进度）从 `Host` 取得；凭证由 Daemon 保管，插件不自己落盘；额度通过可选接口 `Quoter` 提供。

### 5.1 `birdie-plugin-codex`（M1 私有原型，M3 发布）

| magpie 参考来源 | 参考规模 | 保留 | 去掉 |
| --- | ---: | --- | --- |
| `provider/codex_*.go`、`provider/signin*.go` | 约 1.2 万行 | OAuth 登录（PKCE、设备码、本机回调）、token 刷新、模型列表、5 小时 / 周额度窗口 | 读 `~/.codex/auth.json` 和钥匙串、把刷新后的 token 写回 Codex 存储（D20）；Codex app-server、projects、多 home 目录 |
| `gateway/codex_*.go` | 约 1.2 万行 | 请求 ChatGPT 的 Codex 后端（Responses 形状、必要的 header）、错误映射 | 标题/描述生成、子 Agent sealed task、Codex WebSocket（先不做）、`codexrelay`；`codexsummary`（压缩）视需要保留 |

改造要点：M1 先做一个私有原型（新授权 + 一次对话），用来校验 `pkg/plugin` v0 接口，不发布；M3 补齐刷新、额度、错误映射后发布。实现 `Plugin` 和可选的 `Quoter`；出站请求用 `Host.HTTPClient()`；token 由 Daemon 串行调用 `Refresh` 来刷新，遇到 401 返回 `plugin.ErrUnauthorized`；纯 Go（D30）；通过 `pkg/plugin/plugintest` 一致性测试，参照 magpie `internal/gateway/plugin_*_test.go` 的 parity 测试思路。

### 5.2 `birdie-plugin-claude`（M4，开工前先单独做设计评估，并确定 `pkg/plugin` 的可选接口 `SessionAware`，之后 `pkg/plugin` 发 v1）

| magpie 参考来源 | 参考规模 | 保留 | 去掉 |
| --- | ---: | --- | --- |
| `gateway/claude_subscription.go` 及其他 `claude_*.go`、`docs/subsystems/claude-subscription-bridge.md` | 约 1.3 万行 | 运行官方 `claude`（stream-json）、按会话找回进程、挂起工具调用、`--resume` 接续、超时回收、限制并发进程数 | PTY 交互模式（`claudetui`）先不做；Claude Desktop 相关；出口地区检测（D13） |
| `internal/claudecode`、`libc` | 621 | 检测和下载官方 Claude Code、SHA-256 校验、glibc/musl 区分、6 小时检查更新（D28）；下载进度经 `Host.Progress` 推送（SSE `plugin.progress`） | 依赖 `netproxy`、`proc` 的部分改成标准环境变量和最小 exec |
| `internal/tuitools`、`bridgesid`、`claudelock` | 772 | 把调用方工具经 MCP 桥给 `claude`；区分桥产生的会话 | — |
| `provider/claude_setup_token.go` | — | 远端新授权的候选方式（长期、仅推理权限的 token） | — |

### 5.3 其他订阅

Copilot、Gemini Code Assist、Grok、Antigravity，以及 `provider/migrate*.go` 和已退役订阅的残留代码：birdie 不做。社区以后可以按同样的插件接口自己实现。

## 6. 舍弃

| 类别 | magpie 包 / 文件 | 原因 |
| --- | --- | --- |
| 插件体系 | `pluginrt`、`plugins/*`、`plugin`（Bun 宿主、`host.js`）、`middleware`、`jsmod`、`agentplug`、`coderun`、`gwtool`、`gwbudget` | D21、D22：订阅插件走 Caddy 式构建；内部扩展点直接用 Go 接口；不提供 JS 扩展 |
| 界面与入口 | `gui`、`tui`、`cli`、`uilang`、`applog`、`omarchy`、`fonts`、`shortcut`、`webview2env`、`rosetta`、`winarm`、`conptypair`、`h264`、`ccswitchlink`、`notices` 的 GUI 部分 | D4、D5、D6：唯一的界面是 MyGo 桌面端，不做 CLI 和 Web UI |
| 网络 | `mtls`、`oidc`、`handoff`、`egress`、`gateway/lan.go`、TLS/HTTPS 选项、`netproxy` 的系统代理探测 | D13、D32 |
| 多机与云端 | 远程 magpie（`provider/remote*.go`、`gateway/remote*.go`）、`davsync`、`backup`、`groupshare`、`libshare`、`site/`、`stats`、`iconproxy` | D7、D9 取代远程 magpie；同步、分享、遥测不在范围内 |
| Agent 周边 | `library`、MCP Hub、`mcpauth`、`memory`、`memdistill`、`memembed`、`claudemem`、`artifact`、`sessions`、`fasttools`、`imagemcp`、`browsermcp`、`browserext`、`settingsmcp`、`tuidrive`、`tuihelper`、`tune`、`profile`、其余约 90 个 Agent、WSL（`agent/wsl.go`、`wslrun`）、`desktopdir`、`desktopiso`、`cliupdate` | 超出“网关核心 + 基本 Agent 接入”的范围 |
| 网关附加能力 | 识图、生图 / 视频 / 语音 / 实时、内置聊天页、Decisions、statusline、意图分类器 | 同上；搜索、embeddings 等见 §3.3 后置 |
| 订阅（核心内） | `claudetui`、`claudeseal`、`codexrelay`、`qoder`、`migrate*.go`、各已退役订阅代码 | 订阅只以社区插件形式存在（D21）；Claude/Codex 的相关部分只作为插件仓库的参考（§5） |
| 隐私 | `pii`、`native/privacy-filter` | 本地模型太重；规则脱敏后置（§3.3） |
| 其他 | `update`（桌面端用 MyGo 自带的更新）、`fx`、`dayzone`、`bark`、`chatpush`、`upstream`、`awake`、`sqlitedb`、`ghtoken`、`source`、`gitaddr`、`capre` | 不在当前范围，或由 MyGo / 标准做法替代 |

## 7. 需要切断的依赖

| magpie 里的依赖 | birdie 的处理 |
| --- | --- |
| `routes → provider` | `Seat` 自带策略需要的字段，`routes` 不 import provider |
| `usage → plugin / sessions / provider` | 重写；provider 信息由调用方填进记录 |
| `access → provider / settings / edit` | 重写，独立的 `internal/daemon/auth` |
| `catalog / edit → appdir` | 路径由调用方传入 |
| `agent → gateway`（取网关地址和 token 规则） | 改成从实例的 `/api/v1/info` 读推理地址，key 由管理 API 签发；桌面端只经 `pkg/client` 访问 Daemon |
| `codexcat → settings / catalog` | 模型元数据来自管理 API |
| 订阅逻辑混在 `provider.All()` 里 | 订阅账号只经 `pkg/plugin` 接口进入路由候选；`pkg/plugin` 是独立 module，不依赖主仓库的任何包（D23） |
| `gui` 依赖几乎所有包 | 不迁；桌面端只依赖 `pkg/api`、`pkg/client`、`pkg/edit` 和 `pkg/plugin/decl`（界面声明类型），不 import `pkg/plugin` 本身 |

## 8. 按里程碑的迁移顺序

| 阶段 | 移植 | 参考改造 / 新写 |
| --- | --- | --- |
| M1 Daemon | `lastgood`、`steady`、`filelock`、`filememo`、`lazyre`、`netguard`、`stall`、`beat`、`catalog`、`gwmw` 接口、精简 `testenv` | 协议 IR 与转换、路由与回退、路由策略（Smart/order/rotate）、上游转发、流式心跳、精简 Provider 和预设、路由组（含 `auto/<model>`）、用量账本、API Key、管理 header、管理 API（含 `runtime.json`）、插件宿主和 `pkg/plugin` v0 独立模块、`pkg/birdied.Main()`、`birdie-build`；Codex 插件私有原型（参考 §5.1 的登录和请求部分，用来校验接口） |
| M2 桌面端 + 本地 | `edit`、`dirent`、`agentenv` | Agent 抽象与生命周期、4 个 Agent、`codexcat`、`daemonctl`（含端口冲突处理、管理 header 存钥匙串）、卸载、MyGo 页面（参考 magpie 页面划分） |
| M3 多实例 + Codex | — | 多实例管理（含代理认证、推理地址覆盖）和跨实例模型选择器（新写）、`birdie-plugin-codex` 正式版、`plugintest`、插件按模块路径确认（桌面端、`birdied plugins confirm`、`BIRDIE_TRUSTED_PLUGINS`）与安全提示（新写）、构建向导（新写）、`build/Dockerfile`（可参考 magpie 的 `Dockerfile`） |
| M4 Claude 与扩展 | — | `birdie-plugin-claude`（设计评估后，确定 `SessionAware`）、`pkg/plugin` 发 v1、§3.3 的后置能力按需推进 |

## 9. 保留的工程实践

- **状态文件安全写**：原子 rename、`.bak`、`lastgood`；读失败返回错误，绝不当作空（防止“读不到 → 下次写入把数据清掉”）。
- **改用户文件可逆**：stash 记原值、applied 记自己写了什么、漂移检测、只删自己写的部分。
- **扩展点写明失败策略**：只读或增强类 fail-open（路由策略、观察者），安全类 fail-closed（脱敏、限额）。
- **用测试守边界**：参照 `TestPluginsImportOnlyCore`，守住 Daemon 不 import 桌面端；桌面端不 import Daemon 和 `pkg/plugin`（只能用 `pkg/plugin/decl`）；`pkg/plugin` 模块不依赖主仓库；`birdied` 不含 MyGo（见 architecture.md §7）。插件依赖图里不能有主仓库模块，这条由 `birdie-build` 在构建时检查。
- **测试隔离真实用户文件**：`testenv` 的做法。
- **插件一致性测试**：参照 magpie 的 parity 测试做 `plugintest`。
- **子系统设计文档 + LESSONS**：每个子系统一份设计文档，行为变化同 PR 更新；magpie 的 `LESSONS.md` 值得在动手前通读一遍，很多坑同样适用（例如 Windows 上的 rename、读失败当作空）。

## 10. 许可

magpie 是 MIT 许可（`Copyright (c) 2026 yetone`）。移植的代码保留原版权声明，birdie 仓库加 `THIRD_PARTY_NOTICES` 列出来源；参考改造的代码不复制原文，但在设计文档里注明参考来源。magpie 自己引入的第三方代码（如 `internal/qoder` 移植自 CLIProxyAPI）都在舍弃范围内。
