# M1 验收笔记

> 2026-12-06。对照 [01-plan.md](01-plan.md) §1.1 的四条完成标准和 §11 的工作包。设计见 [../subsystems/](../subsystems/README.md)。

## 1. 完成标准

| # | 标准 | 状态 | 依据 |
| --- | --- | --- | --- |
| 1 | 手动配置 Agent 后能用：把网关地址和 API Key 写进 Claude Code、Codex 等 Agent 的配置，能正常对话，包括流式输出和工具调用 | **通过** | 2026-12-06 在容器里实测（`test/manual/agents/`），Claude Code 2.1.337、Codex CLI 0.174.0，每项都是多轮工具调用的真实任务，全部请求 200、没有降级：<br>• Claude Code → Responses 上游（Codex 插件 `codex/gpt-6-luna`），开着推理：9 次请求；<br>• Claude Code → 只有 Chat 协议的上游（本机 magpie 的 `group/deepseek-v4-1-flash`），开着推理（`MAX_THINKING_TOKENS`）：7 次请求，有推理 token，推理状态带回后上游照常接受——**G2 的验收**；<br>• Codex CLI → Responses 上游（原样转发）：3 次请求；<br>• Codex CLI → 只有 Chat 协议的上游：4 次请求，`apply_patch`（自由格式工具）转成函数再转回，补丁正确；没有发 `previous_response_id`——**G3 的 Codex 那一项**。<br>• **pi 1.8.0**（2026-12-06 补测）：`group/gpt-6-luna`（`openai-responses`，Responses → Chat）和 `group/claude-sonnet-5-5`（`anthropic-messages`，Anthropic → Chat）各跑一个运行、改文件、再运行的任务，各 5 次请求全部 200。这两个名字是 birdie 的路由组，成员指向本机 magpie 的同名组。随后把 birdie 里 `mp` 的端点依次换成只有 Messages、Responses、Gemini 一种，pi 的两个模型各跑一遍，6 个组合全部完成任务、请求全部 200（Responses → Anthropic、Anthropic → Responses、Responses / Anthropic → Gemini，以及两种原样转发）。经 Anthropic 端点时有一轮关掉了推理、经 Gemini 端点时函数调用用了占位签名：直接请求 magpie 确认，这两条路上游本来就不返回 thinking 块和 `thoughtSignature`，是 §7.8 第 4 条预期的降级，请求照常被接受。<br>• **Claude Code 和 Codex CLI 经 `mp` 的三种端点**（同一个任务）：6 个组合全部完成、请求全部 200。第一次跑时 Codex 经 Messages、Gemini 端点只发了 1 次请求就说没有执行命令的工具，经 Responses 端点时多数请求被记成 499，都已修复，见 §2。<br>• **Antigravity CLI（agy 1.5.25，取代了 Gemini CLI）**：agy 只说 Gemini API，经 birdie 到 `mp` 的 Responses、Messages、Gemini 三种端点，模型 `group/gemini-4-neon`、`group/claude-sonnet-5-5`、`group/gemini-3-5-flash-lite`，9 个组合全部完成任务、请求全部 200——**G3 的 Gemini 那一项**。第一次跑时 agy 的工具结果在转换时丢了，模型一直重跑同一个命令；另外实测 agy 碰到 Gemini 流里的 SSE 注释行就报错。都已修复，见 §2。<br>第一次跑 Claude Code 时发现并修复了一个转换 bug（§2）。 |
| 2 | 用 curl 加管理 header 能完成所有管理操作 | **通过** | `test/manual/curl-walkthrough.sh` 对真实的 `birdied` 跑了 42 项检查，覆盖管理 API v1 §8.2 的每一个接口：<br>• 包括 `409` 冲突、`401`，以及经路由组的一次推理请求；<br>• 插件授权的几个接口要真人在浏览器里登录，由 e2e（`TestPluginHost`）和 W12 的真实授权覆盖。<br>`/settings` 是 W13 补上的 |
| 3 | `birdie-build` 能编进 Codex 插件原型，并完成一次新授权和一次对话 | **通过** | [07-codex-prototype.md](07-codex-prototype.md) §1：浏览器授权（paste）成功；设备码因为账号没有开启设备代码登录，没有走通 |
| 4 | 桌面端技术验证（W14）有明确结论 | **通过**（有手动项待补） | [02-desktop-spike.md](02-desktop-spike.md)：保留 D5。系统输入法、Windows / Linux 的托盘和真实窗口还要人工检查 |

## 2. 工作包

| # | 工作包 | 状态 | 设计 / 笔记 |
| --- | --- | --- | --- |
| W0 | 骨架与 CI | 完成 | 01-plan.md §3 |
| W1 | 共享工具与存储 | 完成 | [store.md](../subsystems/store.md) |
| W2 | 认证 | 完成 | [auth.md](../subsystems/auth.md) |
| W3 | 管理 API 框架、控制 socket、运维子命令、启停 | 完成 | [daemon-server.md](../subsystems/daemon-server.md) |
| W4 | Provider 与预设 | 完成 | [providers-catalog.md](../subsystems/providers-catalog.md) |
| W5 | 推理面 G1–G3 | 完成；真实 Agent 验收全部通过（Gemini 那一项用 Antigravity CLI） | [gateway.md](../subsystems/gateway.md)、[06](06-gateway-acceptance.md) |
| W6 | 路由 G4–G6 | 完成 | [routing.md](../subsystems/routing.md) |
| W7 | 路由组 | 完成 | [groups.md](../subsystems/groups.md) |
| W8 | 模型目录 | 完成 | [providers-catalog.md](../subsystems/providers-catalog.md) |
| W9 | 用量 | 完成；W13 补上保留期 | [usage.md](../subsystems/usage.md) |
| W10 | 插件宿主 | 完成；`pkg/plugin/v0.1.0` 已打 tag | [plugins.md](../subsystems/plugins.md) |
| W11 | 构建工具与发版流程 | 完成；发版检查已用 `v0.1.0-rc.1` 实际跑过 | [build.md](../subsystems/build.md) |
| W12 | Codex 原型 | 完成；私有仓库 `jorben/birdie-plugin-codex` | [07](07-codex-prototype.md) |
| W13 | 收尾 | 完成，见下 | 本文 |
| W14 | 桌面端技术验证 | 完成（有手动项待补） | [02](02-desktop-spike.md) |

W13 做了什么：

- **`/settings`**：计划 §8.2 有这个接口，但之前没有工作包认领。内容是 `firstByteTimeout` 和用量保留月数，见 [settings.md](../subsystems/settings.md)；后者同时给账本补上了保留期清理。
- **e2e 全流程**（计划 §10）：`TestInferenceFullFlow` 用真实进程走完“生成管理 header → 添加 provider → 签发 key → 四种协议各发一次 → 查用量”，并验证 SIGTERM 时进行中的推理流正常结束。把优雅退出故意改坏后，这个测试会报错。
- **curl 走查脚本**：`test/manual/curl-walkthrough.sh`。
- **文档**：子系统文档的索引、本文；LESSONS 待办的 8 条全部标为已落实。
- **真实 Agent 验收时修的 bug**：Responses 上游的 reasoning 项带回时，`summary` 多出空的 `refusal`、`image_url`，ChatGPT 后端按未知参数拒绝（Claude Code 第 3 轮起 400）。改为只写 `type`、`text`；矩阵测试的假上游现在也拒绝 reasoning 项里的未知字段，旧代码会在第二轮报错。
- **Codex 的 Responses Lite**：Codex 0.174 对 gpt-6 类模型不发 `tools`，工具放在 `input` 第一项的 `additional_tools` 里、按 namespace 分组。birdie 原来只读 `tools`，转换到别的协议时一个工具都没带。现在读 `additional_tools` 和 namespace，namespace 里的工具以 `<namespace>__<name>` 发给别的协议，调用写回 Codex 时还原；原样转发到 Responses 上游时改成普通形状（参照 magpie）。
- **原样转发的流记成 499**：birdie 把 `response.completed` 写给客户端后还要等上游的 EOF，Codex 收完就断开时被记成“客户端走了”，回复其实已经完整送达。现在写出结束标记就算完成。
- **agy 的工具结果丢了**：Antigravity CLI 把 `functionResponse` 放在 role 为 `model` 的 content 里，birdie 按 content 的 role 建消息，工具结果留在助手消息里，转到别的协议时丢掉。现在 `functionResponse` 不管在哪个 role 下都算用户这一侧（参照 magpie）。
- **Gemini 流里的 SSE 注释**：agy 碰到注释行就报错。Gemini 的流不再发心跳，原样转发时也丢掉上游的注释行。
- **`THIRD_PARTY_NOTICES`**：已经覆盖 magpie 移植的包和 models.dev 快照，没有新增的第三方代码。主 module 仍然没有第三方依赖。

## 3. 还要人工完成的

| 事项 | 需要什么 | 步骤 |
| --- | --- | --- |
| W14 的手动项 | 三个平台的真机 | [02-desktop-spike.md](02-desktop-spike.md)；已排进 M2 的 W12（[../m2/01-plan.md](../m2/01-plan.md) §10） |
| Codex：Team 账号的 `Subject`、设备码的完整流程、真实厂商上的刷新 | Team 账号；在账号的安全设置里开启设备代码登录 | [07](07-codex-prototype.md) §1 |
| 退出验收时新建的 ChatGPT 会话（W12 一次、真实 Agent 验收一次） | ChatGPT 的安全设置 | — |

## 4. 已知的限制（带进 M2 / M3）

- 请求体不支持 zstd 压缩，返回 415。
- `count_tokens` 在上游不支持时用粗估算。
- 失败分类的关键词只用测试样例验证过，各家厂商的真实措辞要在使用中校正。
- `build/Dockerfile`、Docker 镜像在 M3。
- `pkg/plugin` 的接口问题清单（[07](07-codex-prototype.md) §3）留给 v0.2。
- `release check` 已在 2026-12-06 用预发布 tag `v0.1.0-rc.1`（`1b5adda`）实际跑过并通过：`pkg/plugin v0.1.0` 的 tag 存在，`birdie-build --birdie v0.1.0-rc.1` 从模块代理构建，`go version -m` 和 `birdied version` 都报 `v0.1.0-rc.1`。它只做检查，不发布二进制和镜像（M2、M3）。

## 5. 怎么重新验收

```sh
go vet ./... && go test -race ./... ./test/fakeplugin/...   # 全部自动化测试，含 e2e
(cd pkg/plugin && GOWORK=off go test ./...)
GOWORK=off go build ./...
# 对一个运行中的 birdied 跑 curl 走查（参数见脚本开头）
sh test/manual/curl-walkthrough.sh
```
