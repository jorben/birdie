# 07 · 隐私脱敏、用量统计与会话

## 1. 隐私脱敏（internal/redact、pii、masking、maskrec）

> 设计文档：`gateway-routing.md` 的 Runtime path 第 2 步；用户文档见 README「隐私脱敏」一节。

- **作用**：请求离开电脑前，把密钥、个人信息、用户自定义词替换成占位符（如 `{{API_KEY_k3v9x2mq}}`）；回复（包括流式文本和工具调用参数）里再换回原值。Agent 看到的始终是真实值。
- **找敏感值的两条路**：
  - 规则（`redact`，9k 行）：API key、私钥、token、连接串密码、邮箱、通过校验位的银行卡号和证件号、IBAN、护照……也支持用户自定义规则（前缀或 RE2）和自定义词。
  - 本地模型（`pii`，8.4k 行）：AstrLink Guard（39 MB int8，中英文）或 Privacy Filter（`native/privacy-filter`，C++ 服务），用来找规则找不到的人名、地址、密码。
- **稳定性**：同一个值永远对应同一个占位符（用 `redact.key` 做带密钥的哈希），所以 prompt cache 和 thinking 签名不受影响。可选“保持 key 的形状”（生成同前缀、同长度的假 key）。
- **处理方式（按类型）**：脱敏 / 只提醒 / 拦截（返回 400）。
- **原值不落盘**：`maskrec` 只记类型、长度和开头几个字符，供「观测 › 脱敏」页做左右对照。
- **失败策略**：开启了脱敏但没有可用的 masker 时 fail-closed（返回 503，绝不原样发出）。
- **插件化**：`gwmw.Masker` 扩展点，由 `plugins/redact` 提供 `masking.Masker`。

## 2. 用量与花费（internal/usage、usageapi、budget、fx、otlp、probelog）

| 能力 | 说明 |
| --- | --- |
| 账本 | `usage.jsonl`，每个请求一行：Agent、模型、provider、key、token（输入/输出/缓存读写/推理）、耗时、花费 |
| 花费 | 按 models.dev 的官方价格计算，支持自定义价格、key / 端点 / 时段倍率、服务档位（Fast/Ultrafast）；人民币显示用 `fx` 汇率 |
| 额度 | 每个 key / 套餐 / 账号的余额和窗口（`magpie quota`），临近重置时提醒（Bark、Telegram、Discord、钉钉、Server酱、Pushover：`bark`、`chatpush`） |
| 上下文 | 每个请求的上下文窗口用了多少、多少来自缓存、被什么占用（`prompt.go` 中的 `inspectPrompt`） |
| 预算 | 给网关 key 设每日 / 每周 / 每月的 token 和花费上限（`internal/budget`，按 `usage.jsonl` 汇总，重启后仍然有效） |
| 导出 | OTLP/HTTP 导出 traces 和 metrics（`internal/otlp`，由 `plugins/otel` 注册为 Observer） |
| API | `/api/usage`（GUI）和 `/v1/magpie/usage`（网关）返回相同的 JSON（`usageapi`） |
| 探测记录 | magpie 自己发的测试和刷新请求单独标记，不计入花费（`probelog`） |
| 自动调优 | `internal/tune` 用历史调用回放，给出压缩和缓存 TTL 的最优设置 |

## 3. 会话（internal/sessions，4.7 万行）

- **只读**解析各 Agent 自己的会话文件：Claude Code 的 `projects/*/<id>.jsonl`、Codex rollout、OpenCode 数据库、Pi / omp、Cline、Cursor CLI、Droid、ZCode、WorkBuddy……
- 输出：每个会话的标题、token、按实际价格算的花费、恢复命令（一键在终端重新打开）。
- 网关会话聚合（`gateway-sessions.md`）：会话身份是 `Agent + 客户端提供的 session id`（`X-Magpie-Session` 或 Agent 自带的会话头），**不会自己编造 id**；可选录制文本。
- Sessions MCP、搜索、导出、管理（`sessions_manage`）。

## 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- 用量账本（`usage.jsonl` + 价格计算）是网关的基础设施，建议跟网关一起迁移，但先只做 token 计数和简单计价。
- 脱敏模块独立性好（依赖少，扩展点清晰），但本地模型部分很重（ONNX、C++ 服务、上 GB 下载），建议先只迁规则部分。
- `sessions` 解析各家私有格式，维护成本高，属于可选功能。
