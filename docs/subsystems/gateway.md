# 子系统：推理面与协议转换

> 代码：`internal/daemon/gateway`（HTTP、模型名解析、转发）、`internal/daemon/wire`（IR 与四种协议的转换）。依据：[M1 计划](../m1/01-plan.md) §7。候选、回退、冷却、亲和、并发、心跳、首字节前的等待上限见 [routing.md](routing.md)；路由组和 `auto/<model>` 见 [groups.md](groups.md)。

## 路由

和计划 §7.1 一致。补充几点：

- 每条路由先认证 API Key，失败时按请求的协议返回 401；没有路由的路径（含 `/api/*`）仍由 W3 的兜底处理。
- 请求体上限 128 MB（解压后），支持 `Content-Encoding: gzip`。**不支持 zstd**：标准库没有，主 module 不引第三方依赖，返回 415。
- Gemini 的路径 `/v1beta/models/{call...}` 从末尾拆出方法，再按 §7.2 解析模型名，所以 `ds/qwen3:8b:generateContent` 和 `ds/m:high:streamGenerateContent` 都能用。`streamGenerateContent` 不带 `alt=sse` 时回 JSON 数组流。
- `/v1/models` 带 `anthropic-version` 头时回 Anthropic 形状，`/v1beta/models` 回 Gemini 形状；都只列调用方 key 允许的规范名。

## 模型名解析（§7.2）

顺序：

1. `group/<id>`：路由组，成员按顺序展开（[groups.md](groups.md)）；
2. `auto/<model>`：所有启用的 provider 里列表中有这个模型的；
3. 列表里完全相同的 `<provider>/<model>`；
4. 裸名：只有一个 provider 提供时就是它，两个以上提供时等同 `auto/<model>`；
5. 带推理档位后缀（`:none` / `:low` / `:medium` / `:high` / `:off`）时，拆掉后缀再做第 3、4 步；
6. 第一个 `/` 之前是 provider id：`/` 之后原样发给上游，即使不在列表里；手动禁用的模型、停用的 provider 返回 404；
7. 都不是：404 `model_not_found`。

key 的模型限制先按规范名检查（`<provider>/<model>`、`group/<id>`、`auto/<model>`），不允许时只留下 key 允许的成员；`count_tokens` 和 Gemini 的 `countTokens` 也检查。

## 选上游协议

provider 有和客户端相同的协议就**原样转发**；否则按 Anthropic → Responses → Chat → Gemini 的顺序选第一个有端点的。前两种协议带推理状态最完整，所以排在前面。

## 原样转发

只改这几处，其余字节不动：

- `model` 换成发给上游的模型 id；
- Chat 的流式请求加 `stream_options.include_usage`；
- 模型名后缀的推理档位写进对应字段；
- 对话里由别的上游留下的推理状态（`bd1.` 开头，见下文）：来源是这个上游就还原，否则去掉；
- 合并 provider 的 `extraBody`。

改过的请求体会重新编码，字段按名字排序。内容不变，所以不影响厂商按 token 前缀算的 prompt cache。Anthropic 协议还会转发客户端的 `anthropic-version` 和 `anthropic-beta`。

客户端要流式、而上游回复的 `Content-Type` 不是 `text/event-stream` 时（ChatGPT 的 Codex 后端就不带），看回复的第一个非空白字节：不是 `{` 或 `[` 就当作 SSE，原样转发和转换都照此处理。

回复原样写回客户端，流式时逐字节转发（上游的注释和心跳也照转；Gemini 的流例外，注释行丢掉，见 [routing.md](routing.md) 的心跳），同时从中读出用量。上游的错误码和错误体原样返回。

## 转换

流程是 `Parse`（客户端协议 → IR）→ `Build`（IR → 上游协议）。回复先解码成 IR：非流式是 `Response`，流式是 `Event` 序列；再渲染成客户端协议。

流式事件是“内容段”的序列：开始、增量、结束，同一时间只有一段打开，最后是 `EvDone`，带停止原因和用量。上游要求流式却回了整段 JSON 时，把它拆成事件后照样按流式写给客户端。

IR 只保留四种协议共有的部分：文本、图片（base64 或 URL）、工具调用、工具结果（可带图片）、推理。服务端工具丢掉，包括 Anthropic 的 `web_search`、`bash`，OpenAI 的 `web_search`、`local_shell` 等，因为别的上游执行不了。Responses 的自由格式工具（Codex 的 `apply_patch`）发给别的协议时，变成只有一个字符串参数 `input` 的函数，调用写回 `custom_tool_call`。

几个容易出错的地方：

| 地方 | 处理 |
| --- | --- |
| Chat 上游的流式用量 | 自动加 `stream_options.include_usage`；DeepSeek 的 `prompt_cache_hit_tokens` 也读 |
| Chat 的推理字段 | 读 `reasoning_content`，也读 OpenRouter / Ollama 的 `reasoning`；写给客户端用 `reasoning_content` |
| OpenAI 的输出上限 | 上游地址是 `api.openai.com` 时写 `max_completion_tokens`，其他写 `max_tokens` |
| Anthropic 的 `max_tokens` | 客户端没给时：目录里的输出上限（最多 32000），查不到时 16384 |
| Anthropic 开推理 | 推理时不发 `temperature` / `top_p`；强制调用工具时不开推理 |
| Anthropic 的工具调用 id | 只能含字母、数字、`_`、`-`；Kimi 的 `functions.Bash:0` 这类 id 会替换掉其他字符 |
| Gemini 的函数调用 | 没有 id 时生成；`functionResponse` 按名字排队、按顺序配对；`functionResponse.response` 写成 `{"output": …}` / `{"error": …}` |
| Gemini 的工具 schema | 用 `parametersJsonSchema` 发，它接受完整的 JSON Schema |
| Gemini 的用量 | `candidatesTokenCount` 不含推理，输出 = candidates + thoughts |
| Responses 上游 | `store: false`；带回的 reasoning 项的 `summary` 只写 `type`、`text`（多余的字段会被拒绝）；要推理时加 `reasoning.summary: auto` 和 `include: ["reasoning.encrypted_content"]` |
| Gemini 的 `functionResponse` 放在 role `model` 下 | Antigravity CLI 就这样发工具结果：不管 content 的 role，`functionResponse` 一律当作用户这一侧的工具结果 |
| Codex 的 Responses Lite | 工具在 `input` 的 `additional_tools` 项里、按 namespace 分组：转换时 namespace 里的工具以 `<namespace>__<name>` 发出（`functions` 不加前缀），调用写回时还原；原样转发到插件以外的 Responses 上游时挪进 `tools`，去掉 `reasoning.context` 和 Lite 标记 |
| `previous_response_id` | 只能原样转发到 Responses 上游；转到别的协议时返回 400，说明原因 |

## 推理状态的往返（§7.8）

上游给的推理状态是 IR Thinking Part 上的 `State`，包含来源（上游协议、provider id）和原始内容：

| 来源 | 原始内容 |
| --- | --- |
| Anthropic | `{"thinking": 文本, "signature": …}`，或 `{"redacted": …}` |
| Responses | 整个 reasoning 项（`id`、`summary`、`encrypted_content`） |
| Gemini | `thoughtSignature` 字符串 |
| Chat | 无（推理文本就在 Part 的 Text 里） |

**封装**：`bd1.` + base64url(JSON `{"p":协议,"v":provider,"d":原始内容}`)。不加密也不签名，因为内容本来就是上游发给这个客户端的。放在客户端协议里的位置：

- **Anthropic** 客户端：thinking 块的 `signature`（流式时用 `signature_delta` 发）；
- **Responses** 客户端：reasoning 项的 `encrypted_content`，推理文本在 `summary`；
- **Gemini** 客户端：随后第一个 `functionCall` 的 `thoughtSignature`；没有工具调用时，挂在最后一个空文本段上；
- **Chat** 客户端：没有位置。Daemon 按工具调用 id 暂存在内存里（`wire.Memory`：1 万条、6 小时），下一轮按 assistant 消息里第一个工具调用的 id 找回。客户端自己带回的 `reasoning_content` 当作来源未知的推理文本，只发给 Chat 上游。

**还原**：只有来源和这次的上游一致时才还给上游，否则丢掉。Anthropic 自己的签名、Google 自己的签名没有 provider 信息，转换时一律丢掉。

**降级**（找不回状态时）：

- Anthropic 上游：带工具调用的上一轮 assistant 消息没有 thinking 块时，这次请求不开推理，否则会被拒绝；
- Gemini 上游：没有签名的第一个 `functionCall` 用 `skip_thought_signature_validator`，这是 Google 文档给的值，magpie 同样这么做；
- Responses 上游：`store: false` 时 reasoning 项本来就是可选的，不需要处理；
- Chat 上游：不处理。DeepSeek 推理模式下缺 `reasoning_content` 会被拒绝，遇到后再加。

降级的说明会写进路由 trace 的 `notes`。

**原样转发时的清理**：客户端在对话中途换过模型，对话里就可能有 `bd1.` 状态。Anthropic 透传时按来源还原或去掉 thinking 块（去掉之后按上面的规则关推理）；Responses 透传时还原或去掉 reasoning 项；Gemini 透传时还原签名，或者换成 `skip_thought_signature_validator`。

## `count_tokens` / `countTokens`

上游是对应协议时转发；Anthropic 协议的上游回 404、405、501 时改用估算。估算按文本 3 字节一个 token、图片一张 1500 个 token 计，故意偏高，因为 Agent 靠它决定什么时候压缩上下文。G6 会换成更好的估算。

## 用量

每次尝试记一条（字段见 [usage.md](usage.md)）。认证、找不到模型这类在发给上游之前就被拒绝的请求不记。花费在写入时按目录价格 × `priceRate` 算好；缓存读写的价格缺失时按输入价计。

## 测试

`internal/daemon/gateway/*_test.go`：

- **假上游**：四种协议各有一份手写的原生回复，流式和非流式各一份，不用 `wire` 生成，免得转换代码的错误在两边对称抵消。
- **矩阵**：4 种客户端协议 × 4 种上游协议 × 流式/非流式。每种组合检查：
  1. 上游收到的系统提示、图片、工具；
  2. 客户端收到的推理、文本、工具调用、停止原因和用量；
  3. 用量记录；
  4. 客户端把回复原样带回后，上游收到自己的推理状态，工具结果和调用对得上。
- **其他用例**：
  - 状态丢失时的降级，透传时去掉别家的状态；
  - 错误的形状；
  - 每种写法的模型限制；
  - `/v1/models` 的三种形状；
  - `count_tokens`；
  - 档位后缀；
  - `previous_response_id`；
  - 自由格式工具的往返；
  - Gemini 的 JSON 数组流；
  - 1 MB 的回复夹着 SSE 注释。

人工破坏过四处：

- 去掉 `include_usage`；
- 不还 Anthropic 签名；
- Chat 客户端不暂存推理状态；
- 账本重复计数。

每一处都有测试报错。
