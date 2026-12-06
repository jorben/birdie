# W5（G1–G3）与 W9 验收笔记

> 2026-12-06。设计见 [../subsystems/gateway.md](../subsystems/gateway.md) 和 [../subsystems/usage.md](../subsystems/usage.md)。

## 已经验证的

| 验收项 | 怎么验证的 | 结果 |
| --- | --- | --- |
| §7.5 矩阵：4 种客户端协议 × 4 种上游协议，流式 / 非流式 | `TestMatrix`：手写的假上游，每种组合两轮（推理 + 工具调用，再带回工具结果） | 32 种组合全部通过 |
| 推理状态的往返（§7.8） | 同上，第二轮检查上游收到的 `signature` / `encrypted_content` / `thoughtSignature` / `reasoning_content` | 通过；封装的 `bd1.` 不会发到上游 |
| 带不回状态时降级 | `TestReasoningStateLost`、`TestPassthroughDropsForeignState` | Anthropic 关推理，Gemini 用占位签名 |
| 图片输入（base64） | 矩阵第一轮带一张 PNG | 四种上游都收到 |
| 用量字段 | 矩阵：输入、输出、缓存读；单测：推理 token | 通过 |
| 上游错误转成客户端的形状 | `TestErrorsInClientShape`（429） | 通过 |
| 裸模型名、列表里没有的 `<provider>/<model>` | `TestResolve` | 都能路由 |
| 每次尝试一条用量记录、流式的 token 不为 0、花费按目录价格计算、探测请求不计费 | `TestInferenceAndUsage`（真实 Daemon） | 通过 |
| 按 `tz` 汇总（含 +05:30、+05:45）、汇总不扫文件 | `usage` 包的测试 | 通过 |
| 真实 birdied 进程 + curl | 本机 Python 写的假 Chat 厂商；Anthropic 客户端两轮工具调用（封装的状态带回后变回 `reasoning_content`）、Responses 流式事件、Gemini JSON 数组流、`count_tokens` 估算、`/v1/models`、404 形状、按 `Asia/Kolkata` 汇总 | 通过；日志、账本、`providers.json` 里都没有 key |

## 真实 Agent（2026-12-06，容器里）

上游是 Codex 插件账号（`codex/gpt-6-luna`），做法见 `test/manual/agents/`：

- **Claude Code → Responses 上游**（转换）：多轮工具调用，开着推理，通过。第一次跑时第 3 轮 400（reasoning 项的 `summary` 多了空字段），已修复，见 [08-acceptance.md](08-acceptance.md) §2。
- **Codex CLI → Responses 上游**（原样转发）：读文件、改文件，通过；没有发 `previous_response_id`。

- **Claude Code → 只有 Chat 协议的上游**（本机 magpie 的 `group/deepseek-v4-1-flash`，birdie 里的 provider 只配了 Chat 端点），开着推理：多轮工具调用通过（G2）。
- **Codex CLI → 只有 Chat 协议的上游**：用 `apply_patch` 修两处 bug，通过；没有发 `previous_response_id`（G3 的 Codex 项）。

下面四项都已用真实 Agent 验证（见 [08-acceptance.md](08-acceptance.md) §1）。Gemini 那一项改用 Antigravity CLI（agy）：Google 已经用它取代了 Gemini CLI，它同样只说 Gemini API。

## 还没验证的（需要真实厂商的 key 和真实的 Agent）

计划 §7.4 的 G1–G3 验收要用真实的 Agent 走一遍。这台机器上没有装 Claude Code、Codex、Gemini CLI，也没有厂商的 key，所以这次没有做。步骤如下：

**准备**：启动 birdied，用 `birdied admin-header add` 生成管理 header，加 provider，签发一个 key（下文记作 `$KEY`），推理端口记作 `$URL`（默认 `http://127.0.0.1:3525`）。

1. **G1：Claude Code → Anthropic 协议的 provider（原样转发）**
   - 环境变量：`ANTHROPIC_BASE_URL=$URL`、`ANTHROPIC_API_KEY=$KEY`、`ANTHROPIC_MODEL=<provider>/<model>`。
   - 完成一次带工具调用的对话。
   - 预期：`count_tokens` 被转发；`GET /api/v1/usage/records` 里有记录，token 不为 0。
2. **G2：Claude Code → 只有 Chat 协议的 provider**（如 DeepSeek 的 Chat 端点）
   - 完成多轮工具调用，其中至少一次开着推理（Claude Code 里开 thinking）。
   - 预期：第二轮以后不报 “reasoning_content must be passed back” 之类的错误；用量里的 `upstreamProtocol` 是 `chat`。
3. **G3：Codex → 只有 Chat 协议的 provider**
   - 在 `~/.codex/config.toml` 里加一个 `wire_api = "responses"` 的 provider，`base_url = "$URL/v1"`，`env_key` 指向放 `$KEY` 的环境变量。
   - 预期：完成一次改文件的任务（`apply_patch` 是自由格式工具，会转成函数再转回来）。
   - 同时确认 Codex 在 API Key 模式下不发 `previous_response_id`。如果发了，会得到 400 和说明。
4. **G3：Antigravity CLI（agy，取代了 Gemini CLI）→ Anthropic 协议的 provider**
   - `~/.gemini/antigravity-cli/settings.json` 设 `"modelProvider": "gemini"`，在 `customModelsConfig.customModels` 里登记模型（`{"apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "modelName": "<provider>/<model>"}`）；环境变量 `GOOGLE_GEMINI_BASE_URL=$URL`（不带 `/v1beta`）、`GEMINI_API_KEY=$KEY`；`agy --model <登记的名字> -p "<任务>"`。agy 对不在本机的地址要求 https。
   - 预期：完成一次带工具调用的对话。

每一步出问题时，记下 birdied 日志（`--log-level debug`）和 `usage/records` 里那条记录的 `status` / `error`。

## 已知的限制

- 回退、冷却、并发、心跳、首字节前的等待上限已在 W6 完成，见 [../subsystems/routing.md](../subsystems/routing.md)。
- 不支持 zstd 压缩的请求体，返回 415。
- `count_tokens` 的估算很粗，按 3 字节一个 token 计。
- 账本暂不按保留期清理，等 `/settings`。
