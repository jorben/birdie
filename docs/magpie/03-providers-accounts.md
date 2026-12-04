# 03 · Provider、账号与模型（internal/provider、internal/catalog）

> 设计文档：`docs/subsystems/providers-accounts.md`、`provider-plugins.md`。
> 规模：`internal/provider` 394 个非测试文件，12.7 万行；`internal/catalog` 6.9k 行。

## 1. 三类上游

| 类型 | 来源 | 存储 |
| --- | --- | --- |
| **Provider（API Key）** | 用户手填或从预设添加：一个端点加一个或多个 key | `providers.json`（0600）。**从不读环境变量里的 key** |
| **订阅账号** | 读 Agent 自己的登录信息（如 `~/.codex/auth.json`、Claude Code 的 `.credentials.json` 或 macOS 钥匙串），或在 magpie 里登录 | Agent 自己的存储（不复制）或 `logins.json` |
| **插件账号** | OpenCode 插件负责登录、列模型、发请求 | `plugin-auth.json`（OpenCode `auth.json` 格式） |

`provider.All` 把三者合并成统一的 `Provider` 列表供网关使用。订阅发现可以关掉（设置 → 隐私，或 `MAGPIE_NO_ACCOUNTS=1`）。

## 2. 核心数据结构

**`Protocol`**（`provider.go`）：`chat`、`responses`、`anthropic`、`gemini`。

**`Provider`**（`provider.go`，字段 100 多个），主要分组：
- 身份：`ID`、`Name`、`Was`（改名前的 id）、`Icon`、`Preset`
- 端点：每种协议一个 base（`Chat`、`Responses`、`Anthropic`、`Gemini`）、`BaseAPI`、`Decide`
- 鉴权：`Key`、`Keys []KeyAccount`、AWS `AccessKeyID/SecretAccessKey/SessionToken`、`AuthHeader`、`ClientCert`
- 路由：`Fallback`、`Routing`、`Sink`、`UseFirst`、`Affinity`、`MaxConcurrency`、`MaxAccounts`、`AccountConcurrency`、`AccountWeights`、`QueueLimit/QueueWait`、`MaxRPM`、`MaxSessions`、`Patience`、`FirstToken`
- 计费 / 额度：`PriceRate`、`Billing`、`RateWindows`、`QuotaRest`、`CountFree`、各种 key 级价格倍率
- 请求改写：`Headers`、`ExtraBody`、`ReplyHeaders`、`PassHeaders`、`StreamOff`、`HTTP1`、`InsecureTLS`、`Unredacted`、`NativeCompaction` 等

**`Account`**（`account.go`）：`Agent`、`User`、`Plan`、`Home` 等，表示“某个 Agent 登录着的账号”。

**`Group` / `Member`**（`group.go`）：路由组。主要字段有 `Members`、`Routing`、`Affinity`、`Rules`、`Classifier(+More)`、`IntentSure`、`ClassifyPrompt`、`Effort`、`Context`、`Compact`、`Weights`、`Accounts`/`Keys`（绑定账号或 key）、`Redact`、`Auto`（自动发现的组）。

## 3. 功能模块（按文件前缀归类）

| 模块 | 说明 | 代表文件 |
| --- | --- | --- |
| Provider 存储与 CRUD | 原子写、改名、合并同厂商多 key、无 key 的本地 provider | `provider.go`、`keys*.go` |
| 预设 | 约 100 个厂商预设（Anthropic、OpenAI、DeepSeek、Kimi、GLM、MiniMax、火山方舟、百炼、OpenRouter、Ollama、LM Studio……），带区域、套餐 | `presets.go`、`zhipu*`、`stepfun*`、`mistral*`… |
| 模型列表 | 优先厂商自己的 `/models`，再用 models.dev 目录补名称、上下文窗口、推理档位；定时刷新、自动纳入规则；按 Agent 的模型挑选 | `models.go`（5k 行）、`modelprefs.go`、`internal/catalog` |
| 订阅账号 | 读各 Agent 的凭证、刷新 token 并写回原处 | `account*.go`、`logins.go`、`signin*.go`、`codex_*`（35 个文件）、`claude_*`、`copilot_*`、`google.go`、`grok*`… |
| 已迁移到插件的订阅 | Antigravity、Cursor、Devin、Kiro、Qoder、WorkBuddy、ZCode、Zed 等已退役，代码只剩“把旧账号搬到插件”的 mover | `migrate*.go`（10 个文件），见 `AGENTS.md` |
| 插件账号 | 把插件声明的 provider 和登录接进来 | `plugins.go`、`pluginsignin.go`、`plugin_usage.go` |
| 路由组 | 用户组、自动发现组 `auto/<model>`、嵌套、规则、分类器、暂停规则、按文件夹/时间的条件 | `group*.go`、`rule*.go`、`decide.go` |
| 额度与余额 | 订阅窗口（5 小时 / 周）、余额 URL 自定义解析、配额组、额度历史、提醒、预热（warm-up）、签到 | `quota*.go`、`planquota.go`、`balance.go`、`subscription_usage.go`、`window*.go`、`checkin*.go` |
| 导入 | 从 CC Switch、Claude Code、Codex、Alma 导入 provider；“添加到 magpie”链接 | `importapps.go`、`import*.go` |
| 远程 magpie | 把另一台 magpie 当作 provider：共享它的 provider、账号和组 | `remote*.go`（14 个文件） |
| 测试与探测 | 编辑器里的 Test、Detect API、单模型探测 | `test.go`、`internal/probelog` |
| 云厂商签名 | Vertex（ADC / express key）、Bedrock（SigV4）、Bedrock Mantle | `google.go`、`internal/sigv4` |

## 4. 模型命名约定

- 普通模型：`<provider-id>/<model-id>`，例如 `deepseek/deepseek-v4-pro`
- 路由组：`group/<id>`
- 自动发现组：`auto/<model>`（模型 id 按厂商的拼写，不带厂商前缀）
- Effort 后缀：`<model>:low|medium|high|none`，`off` 在内部等同 `none`
- 订阅账号作为 provider，例如 `claude/claude-opus-5-5`、`copilot/...`

## 5. 模型目录（internal/catalog）

读 models.dev 目录（magpie 自己的缓存或 OpenCode 的缓存）、Codex 的模型缓存，都拿不到时用内置的小列表兜底，保证选择器里不会空着。提供上下文窗口、价格、推理档位、模态等元数据，用量页的花费计算也靠它。

## 6. 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- `Provider` 结构字段太多，大部分是针对单个厂商或单个用户需求加的开关，迁移时建议只保留“端点 + key + 协议 + fallback + 并发”这几项，其余做成扩展字段。
- 订阅账号部分（尤其 Claude / ChatGPT / Copilot）跟各家私有协议和服务条款牵扯很深，magpie 自己也在把它们逐步挪到插件里，迁移时最好别带进核心。
- `models.go`、`group.go`、`provider.go` 三个文件加起来约 1.1 万行，耦合比较重。
