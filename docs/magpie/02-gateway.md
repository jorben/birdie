# 02 · 网关（internal/gateway）

> 设计文档：`docs/subsystems/gateway-routing.md`（4,667 行）、`gateway-sessions.md`、`gateway-middleware.md`、`gateway-request-hooks.md`、`claude-subscription-bridge.md`。
> 规模：443 个非测试文件，17.4 万行，1,656 个测试文件。是 magpie 最大、最核心的包。

## 1. 职责

本地 LLM 端点，默认监听 `127.0.0.1:3425`（`DefaultAddr`）：
- 对外提供多种协议，Agent 用自己习惯的协议发请求；
- 把每个请求路由到能提供该模型的 provider / key / 账号；
- 上游协议不同时做**协议转换**（流式、工具调用、推理内容都覆盖）；
- 上游在还没往客户端写任何内容前失败，就**回退**到下一个候选；
- 额外承担：MCP 服务器托管与转发、管理 API、用量/路由/会话记录、图片/视频/语音/搜索等工具能力。

## 2. HTTP 端点（`gateway.go` 中 `Handler` 注册，约 127 条）

| 类别 | 主要路由 |
| --- | --- |
| 推理协议 | `POST /v1/chat/completions`、`/v1/responses`（含 WebSocket `GET /v1/responses`、`/v1/responses/compact`）、`/v1/messages`、`/v1/messages/count_tokens`、Gemini 的 `generateContent`；以上都同时支持不带 `/v1` 的写法 |
| Ollama 兼容 | `GET /api/tags`、`/api/version`，`POST /api/show`、`/api/chat`、`/api/generate` |
| 模型列表 | `GET /v1/models`、`/v1/models/{id}` |
| 多模态 / 其他 | `/v1/images/generations`、`/edits`，`/v1/videos*`，`/v1/audio/transcriptions|translations|speech`，`/v1/realtime`，`/v1/embeddings`，`/v1/rerank`，`/v1/decisions`（OpenAI Decisions API） |
| 原样透传 | `NativePath{provider}/{path...}`：直接把请求转给某个 provider 的原生接口 |
| MCP | `/mcp/{name}`（代理远程 MCP，带 OAuth）、`/mcp/run/{name}`、搜索 / 识图 / 记忆 / 会话 / 设置 / Artifacts 等内置 MCP、`/mcp/magpie/hub/<agent>`（MCP 路由） |
| magpie 自有 API | `/v1/magpie/quotas`、`usage`、`usage/requests`、`route`、`trace`、`concurrency`、`limit`、路由事件流、statusline、admin、网关 key 签发/吊销、OIDC 换 key、远程 magpie 的 cards/library/agent-models/refresh/update、诊断（heap/cpu/goroutines）、热更新重启 |
| 页面 | 内置聊天页（`ChatPagePath`）、key 页、加入页（局域网）、Artifacts 页 `/a/<id>/` |

调用方识别（`agentOf`）：先看路径里的 Agent 名，再看 token（本地通用 token `magpie`，每个 Agent 一个 `magpie-<agent>`），最后看 User-Agent。

## 3. 协议中间表示（IR）与转换

- `ir.go` 定义四种协议共有的形状：`Request`、`Message`、`Part`（按 `Kind` 区分 text/image/tool_call/tool_result/thinking…）、`Tool`、流式 `Event`、`Usage`、`Result`。
- 每种协议一对函数：`parseChat`/`renderChat`（`chat.go`）、`parseAnthropic`/`renderAnthropic`（`anthropic.go`）、`parseResponses`/`renderResponses`（`responses.go`）、`parseGemini`/`renderGemini`（`gemini.go`）。
- 同协议时尽量**原样转发**（只按目标规整少数字段），不同协议时才走 IR。
- 流式：`stream*.go`、`sse*.go` 把上游事件流转换成 Agent 那一方的事件流。
- 大量“厂商怪癖”补丁：`thinking*`、`reasoning*`、`effort*`（推理档位映射）、`claudeseal`（Claude 签名推理在 Responses 客户端里往返）、`codexsummary`（Codex 压缩）、无名工具调用、空 id 等。
- 性能：`fastjson.go` 实现按字段懒解析，避免对几 MB 的长对话请求体反复整体解码。

## 4. 主链路（函数级）

```
handle(proto)                         gateway.go
  └ readBoundedRequestBody            request_bounds.go（限长、解 gzip/zstd）
  └ serveAgent                        middleware.go
       ├ 会话身份 / 录制               gateway-sessions
       ├ 异步请求钩子（Bun 插件）       gateway-request-hooks
       ├ gwmw.Agent 链（JS 中间件）     internal/middleware
       └ serve                         gateway.go:3054
            ├ 脱敏 redacted            redact.go（gwmw.Masker）
            ├ key 权限 / 禁用模型 / 预算
            ├ 模型解析：档位替身、group/、auto/、子 Agent 模型、effort
            ├ 规则 ruleFor              rules.go（意图分类器、文件夹/Agent/时间/条件）
            ├ plan / planGroup          fallback.go（候选）
            ├ 策略排序                  routes.Strategy（smart 为内核，其余在 rotation 插件）
            ├ 过滤：sealedReaders、allowedCandidates、capHeld、lanes 并发
            └ 候选循环 → attempt        gateway.go:6990
                   └ forwardOnce        gateway.go:7482（代理、TLS、HTTP/2、stall 检测）
```

## 5. 路由与回退的关键机制

| 机制 | 说明 | 主要源码 |
| --- | --- | --- |
| 候选 | 每个启用的 key / 账号一个候选，再加 provider 的 `Fallback` 模型；冷却中的排最后（`restLast`） | `fallback.go` |
| 排序策略 | 默认 `smart`（优先快重置、少浪费）；`order`、`rotate`、`usage`、`pace`、`weight`、`free`、`fast`、`drain`、`cheap` 等由插件提供 | `internal/routes`、`plugins/rotation` |
| 路由组 | 把多个模型当一个模型（`group/<id>`）；可嵌套；“发现组” `auto/<model>`：两个以上 provider 都提供的同一模型自动成组 | `provider/group.go` |
| 规则 / 意图路由 | 每轮开始时决定，整轮保持；用小模型分类意图（含 OpenAI Decisions/Jev），还能按文件夹、Agent、时间窗、token 数、effort 条件匹配；暂停规则 | `rules.go`、`classify.go`、`decide.go` |
| 亲和 | 对话粘在回答过它的账号上，保住厂商的 prompt cache；模式 auto/session/turn/off/strict，持久化在 `affinity.json` | `affinity.go` |
| 冷却（rest） | 失败分类：额度用尽 30 分钟起，阶梯退避（30m→2h→8h→1d→3d→1w），记在 `rests.json`；429 下沉（Sink） | `routing.go`（`failure`） |
| 并发与排队 | 每个 key / 账号的 `MaxConcurrency`、`QueueLimit`/`QueueWait`、`MaxSessions`、`MaxRPM`、`MaxAccounts` | `lanes`、`cap*.go` |
| 压住回复 | `holdWriter` 在确认上游正常前不往客户端写，所以失败可以无感切换 | `gateway.go` |
| Patience | 组内全部成员“忙”（408/5xx/529/Cloudflare 52x）时再等一会儿重试 | `patience.go` |
| 额度上限 | 账号按窗口（5 小时 / 周）占比或绝对量封顶（`AccountWindowCaps`） | `capHeld` |
| Trace | 每次决策（候选、冷却、谁回答了）写入路由历史，Routing 页面实时展示 | `trace.go`、`route_events.go` |

## 6. 特殊上游（体量很大，迁移时要单独评估）

| 上游 | 方式 | 文件 |
| --- | --- | --- |
| Claude 订阅 | 不直接调 API，而是**驱动本机真实的 `claude` 二进制**（`-p` stream-json 或 PTY 交互模式），用 MCP 把调用方 Agent 的工具桥接过去；跨轮次找回同一个 Claude Code 进程或会话 | `claude_subscription.go`（9k 行）、`internal/claudetui`、`tuitools`、`bridgesid` |
| ChatGPT / Codex 后端 | ChatGPT 账号走 Codex 的后端协议（含 WebSocket、压缩、标题生成、子 Agent 封印任务） | `codex_*.go`（30 个文件） |
| Copilot、Gemini Code Assist、Grok、Vertex、Bedrock（SigV4）等 | 各自的鉴权和接口差异 | `copilot*.go`、`codeassist.go`、`vertex.go` 等 |
| 插件账号 | 请求交给 OpenCode 插件的 `fetch`（Bun 宿主内） | `plugin_*.go`、`internal/plugin` |
| 远程 magpie | 一个 magpie 使用另一台 magpie 的 provider / 账号 / 组 | `remote*.go` |

## 7. 附带的能力（可选模块）

- 联网搜索：给不会搜索的模型代为搜索（多个搜索 API，带 key 轮换）`search*.go`
- 识图：给不支持图片的模型先转文字描述 `vision*.go`
- 生图 / 视频 / 语音 `draw.go`、`image*.go`、`video*.go`、`speech*.go`
- 内置聊天页 `chatpage*.go`
- 浏览器扩展中继 `browser*.go`
- 局域网共享 `lan.go`，TLS/mTLS
- 保持唤醒 `internal/awake`
- 状态栏（Claude Code statusline）`statusline`
