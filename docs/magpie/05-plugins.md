# 05 · 插件体系

magpie 里有**三套互相独立的“插件”**，名字相近，容易搞混：

| 体系 | 是什么 | 运行在哪 | 源码 | 设计文档 |
| --- | --- | --- | --- | --- |
| A. 内置插件 | magpie 自己的可开关功能模块（Go 包） | 进程内，编译进二进制 | `internal/pluginrt` + `plugins/*` | `plugin-runtime.md` |
| B. OpenCode 插件 | npm 上的 OpenCode provider/auth 插件，负责订阅登录、列模型、发请求 | Bun 子进程（`host.js`） | `internal/plugin` | `provider-plugins.md` |
| C. JS 网关中间件 / Agent 插件 | 用户写的 JS：`onRequest`、`onEvent`、`onResponse`、路由策略、`onUsage`；或描述一个 Agent | 进程内的 moejs（纯 Go JS 引擎） | `internal/middleware`、`internal/agentplug`、`internal/jsmod` | `gateway-middleware.md` |

## A. 内置插件运行时（internal/pluginrt）

起因是用户反馈“功能太多了”，于是把“不是每个人都需要”的部分做成可开关的插件。

- **注册**：每个插件在 `init` 里调 `pluginrt.Register(Manifest)`；`plugins/all` 汇总 import，只有 `main.go` 引用它。内核从不 import 插件，插件之间也不互相 import，只通过 service 通信（由 `TestPluginsImportOnlyCore` 保证）。
- **Manifest**：`ID`、`API`（如 `"^1"`）、`Requires`/`Provides`（service 名）、`Essential`、`InUse`（是否在用，在用就不能关）、`Apply(ctx)`、`Parts`（占用的窗口槽位）、设置 schema。
- **生命周期**：`Runtime.Reconcile(on, config)`。先按“最新的先关”的顺序关掉不再需要的插件；再反复启用依赖已满足的插件。状态有 `off` / `pending` / `active` / `failed`，一个插件 panic 不会影响其他插件。
- **Ctx**：`OnDispose`、`Contribute(slot,key)`、`Provide(name,v)`、`Service(name)`、`Config`。
- **配置**：`plugins.yml`，有 `preset: essentials | all` 加每个插件的 `{id, enabled, config}`。设置由 Go struct 的 tag 生成 JSON Schema，窗口自动画表单。

### 网关扩展点（P3）

| 扩展点 | 包 | 失败策略 | 使用它的内置插件 |
| --- | --- | --- | --- |
| 观察者 Observer | `usage.Observer` | 只读，不影响请求 | `otel`（OTLP 导出） |
| 路由策略 Strategy | `internal/routes` | fail-open（出错时按列表顺序） | `rotation`（smart 之外的 7+ 种策略）、`groups`（用户路由组） |
| 中间件 Middleware | `internal/gwmw`：`Agent`（请求/回复）、`Masker`（脱敏） | Agent 中间件 fail-open；Masker **fail-closed** | `middleware`（JS 链）、`redact`（脱敏） |
| 工具 Tool | `internal/gwtool` | 没有插件提供时既不提供也不应答 | `search`（联网搜索）、`tools`（插件工具 MCP） |
| 预算 Budget | `internal/gwbudget` | **fail-closed** | `budget`（网关 key 限额） |

### 14 个内置插件

| 插件 | 作用 | 类型 |
| --- | --- | --- |
| `gateway` | Gateway 页（网关状态、key、接入说明、近期调用） | 页面，Essential |
| `routing` | Routing 页（实时路由决策）和路由组编辑器 | 页面，Essential |
| `groups` | 用户自建路由组（关掉后网关不再列出、也不路由这些组） | 策略点 |
| `rotation` | smart 之外的路由策略 | 策略点，Essential |
| `middleware` | JS 网关中间件链 | 中间件点，Essential |
| `redact` | 隐私脱敏 | 中间件点（Masker），Essential |
| `budget` | 网关 key 的 token/花费限额 | 预算点 |
| `search` | 替不能联网的模型搜索 | 工具点 |
| `tools` | 把插件提供的工具以 MCP 形式给所有 Agent | 工具点 |
| `otel` | OpenTelemetry 导出 | 观察者 |
| `usage` | Usage 页 | 页面 |
| `sessions` | Sessions 页 | 页面 |
| `library` | Library 页 | 页面 |
| `warmups` | 订阅窗口预热、每日签到 | 后台任务 |

前端对应部分在 `internal/gui/assets/plugins/<id>/`，由窗口内核（`kernel.js`：slot、错误边界、组件 kit）加载。后续阶段 P4–P6 允许社区插件挂到这些扩展点，还能往页面里加面板、往菜单里加项。

## B. OpenCode 插件宿主（internal/plugin）

- 兼容 OpenCode 插件 API（`@opencode-ai/plugin` v1）：`auth` 钩子提供登录方式，`loader` 的 `fetch` 负责发请求，`config`/`provider` 钩子提供模型。
- 第一次添加插件时下载 **Bun**，所有插件跑在**同一个** Bun 进程里（`host.js`），magpie 通过 stdin/stdout 跟它通信。
- 状态：`plugins.json`（插件列表、顺序、options）、`plugins/`（npm 包）、`plugin-auth.json`（登录信息）。
- 支持国内镜像、GitHub 源、自动更新、`withdrawn`（下架插件，不再提供给新用户）。
- 已退役的内置订阅都改由社区插件服务（`@magpie-community/opencode-*-auth`），迁移逻辑在 `provider/migrate*.go`。
- 插件也可以提供 Agent（`magpie.agent`）、工具（OpenCode tool hook，经 `tools` 插件变成 MCP）、异步请求钩子。

## C. JS 网关中间件（internal/middleware）

- 发现：`package.json` 里的 `magpie.middleware`（别名 `magpie.gateway`），或 `*.middleware.js` / `*.gateway.js` 文件。
- 钩子：`onRequest`（可以改写或拒绝）、`onAccount`、`onProvider`、`onEvent`（每个流事件）、`onResponse`；`strategies`（自定义路由策略，注册为 `<插件>/<名>`）；`onUsage`。
- 在 moejs 里运行，每个流事件的钩子开销大约 1 µs；有调用次数、耗时、失败统计；钩子抛错或超时就原样放行（fail-open）。
- 社区现成中间件：`param-override`、`model-map`、`system-prompt`、`word-guard`、`think-tags`（大多对应 New API 的渠道功能）。

## 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- **A 的 pluginrt 设计很干净**（约 1k 行，只依赖 appdir/beat/filelock/filememo），是 birdie 用来“控制复杂度”的现成骨架：核心保持最小，其余功能都挂到扩展点上。建议优先迁移。
- B 依赖 Bun 和 OpenCode 插件生态，适合当作可选能力，第一期可以先不做。
- C 依赖 moejs，体量小、价值高（用户自定义改写），可以按需迁移。
