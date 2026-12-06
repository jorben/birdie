# 子系统：本地 Agent 管理与声明引擎

> 代码：`pkg/agentdecl`（声明的类型和结构校验，只依赖标准库）、`internal/desktop/agentdecl`（引擎）、`internal/desktop/localhost`（接入、换模型、漂移、断开、同步）、`internal/desktop/agents`（内置声明）、`test/manual/agentwire`（容器里验收用的小工具）。依据：[M2 计划](../m2/01-plan.md) §7，W7、W8；D37。

## 声明（`pkg/agentdecl`）

一个 Agent 就是一份声明：`schema`（`birdie.agent/v0`）、`id`、`name`、`protocol`（决定 `{{endpoint}}` 的后缀：`chat`、`responses` 加 `/v1`，`anthropic`、`gemini` 不加）、`detect`、`connect`（`config` 或 `launch`）、`files`、`launch`、`notice`。每个文件有路径（可以按平台给）、`alt`（同一个文件的其他名字，已存在的优先）、`format`（`json`/`jsonc`/`toml`/`yaml`/`env`）、`dirEnv`、`owned`、`fields`。字段的 `kind` 是 `endpoint`/`secret`/`model`/`modelList`/`fixed`；`follows` 是跟随主模型的次要字段；`modelList` 用 `each` 给每个模型一项的模板，`shape` 是 `array` 或 `map`；`generator` 是具名生成器。

模板变量：`{{endpoint}}`、`{{origin}}`、`{{apiKey}}`、`{{model}}`、`{{instanceName}}`；`modelList` 的 `each` 里另有 `{{model.id}}`、`{{model.name}}`、`{{model.context}}`、`{{model.maxOutput}}`、`{{model.efforts}}`（整个字符串只是一个变量、值又不是字符串时写进去是那个类型：数字、数组）；`{{file:N}}` 是第 N 个文件解析后的路径（launch 的命令、Codex 的 `model_catalog_json`）。

**看不懂就不加载**：`Parse` 用 `DisallowUnknownFields`；`schema` 不是这个版本的、`kind`/`connect`/`format`/`protocol`/生成器/模板变量不认识的，返回 `*SchemaError`（界面提示“需要更新桌面端”），整份拒绝。结构上另外要求：恰好一个主模型字段、至少一个 `secret`（`config` 方式还要 `endpoint`）、同一个文件里键不重复、`{{apiKey}}` 只出现在 `secret` 字段里（也不能上命令行）、`secret` 字段必须用 `{{apiKey}}`。

## 引擎（`internal/desktop/agentdecl`）

- **路径**（`Env.Resolve`、`Env.Check`）：只能以 `~/`、`${XDG_CONFIG_HOME}`、`${APPDATA}`、`${LOCALAPPDATA}` 或 `dirEnv` 里的变量开头，不能含 `..`；`dirEnv` 第一个设了的变量把文件放到那个目录下。解析符号链接之后必须在主目录或标准配置目录下（内置声明的路径来自 Agent 自己的变量时例外），不在禁区里：birdie 自己的两个数据目录、`~/.ssh`、`~/.gnupg`、各平台的自启动目录（`LaunchAgents`、`systemd`、`autostart`、开始菜单）、`~/bin` 和 `~/.local/bin`、shell 的启动文件（含 `ZDOTDIR`）、`.gitconfig`/`.netrc`/`.npmrc`/`.pypirc`、PowerShell 的配置目录。比较时两边都解析链接（macOS 的 `/var`），macOS、Windows 上不分大小写。**加载时检查一次，`Plan` 和每次写入前再检查一次**。
- **加载**（`Load`）：内置的总是加载；用户目录 `agents/*.agent.json` 按文件名顺序加载，看不懂的、id 和已加载的重复的、要写的文件和键（或独占的文件）和已加载的冲突的、路径不允许的，逐个拒绝并给出原因，不影响别的。非内置的 `Confirmed` 由 `agents/confirmed.json`（id → 内容的 SHA-256，0600）决定：内容一变就要重新确认。key 名：内置是 id，非内置是 `ext-<id>`，dev 构建再加 `-dev`。
- **读写**（`Read`、`Write`）：值一律用 JSON 表示。JSON/JSONC 和 YAML 经 `pkg/edit` 按键路径改；TOML 的键是“表名.键”（没有点就是顶层键），非字符串的值拼成 TOML 字面量（数组、内联表）；env 是变量名。文件解析不了时 `Read` 返回 `*ErrUnreadable`（当作“未知”，不当作“没有”），`Write` 拒绝，文件不动。一个文件的多个键一次写完，中途失败时回到原样。`owned` 的文件新建时是 0600。删除可以带 `Prune`：删掉键之后，从上一级往上直到接入时 birdie 新建的那一级（`MissingAncestor`），变成空对象的一起去掉，用户在里面另加了键的保留。
- **计划与试写**（`Plan`、`DryRun`）：`Plan` 渲染要写的值，可以只算某些 kind（换模型只要 `model`，同步只要 `endpoint` 或 `modelList`）。`DryRun` 给出确认框里的差异：每个文件、每个键现在的值和要写的值；`secret` 两边都只露末尾 4 位，`fixed` 原样显示（它们最可能被拿来执行命令）。试写和实际写入用的是同一份 `Plan`，测试比对两者一致。
- **`--check-agent`**：`birdie-desktop --check-agent <文件>` 校验一份声明（含和内置声明的冲突），打印解析出来的路径和用占位值的试写差异，不改任何文件。

## 接入核心（`internal/desktop/localhost`）

状态文件在桌面端数据目录的 `agents/`，都是 0600，经 `atomicfile` 写（`.bak` 和文件同一代）：

- `stash.json`：每个 Agent 第一次接入前每个要动的文件的快照（字节，或“不存在”），和每个要改的键的原值（或“不存在”，加 `Prune`）。之后的换模型、同步只补上还没存过的键，不覆盖。**里面可能有用户自己的密钥**（接入前写在配置里的厂商 key），只用来还原。
- `applied.json`：目标实例、Daemon 的 `instanceId`、推理地址、key 的 id 和名字、模型、launch 命令，以及每个文件 birdie 写进去的值（密钥只存哈希）和**最后一次写完时整个文件的哈希**。

两个文件任何一个读不出来（连 `.bak` 也坏了）时返回 `ErrStateUnreadable`，接入、断开都拒绝（§4.3）。

| 操作 | 做法 |
| --- | --- |
| `Connect` | 只接受已确认的声明。§7.3：推理地址的 `/healthz` 返回的 `instanceId` 必须和管理面一致（D36）；模型必须在 `/models` 里；签发 key（`a.KeyName`）；存 stash；所有文件一起写（中途失败时每个文件都回到原样）；记 applied；`DELETE /keys?name=&keep=` 清掉同名的旧 key。签发之后任何一步失败，新 key 立即吊销，配置不变，第一次接入的 stash 也撤掉 |
| `ChangeModel` | 只写 `model` 字段（主模型和跟随它的），不换 key |
| `Disconnect` | 逐个文件：现在的哈希等于 applied 里记的（没有别的东西动过）就放回快照，接入前不存在的删掉，逐字节还原；不等就只把 birdie 写的键按 stash 改回去（原来没有的删掉并 `Prune`），其余改动保留，文件不删；文件被删掉了就不建回来；`owned` 的一律删掉。所有文件一起：中途失败时都回到原样。然后吊销 key；Daemon 离线时配置照常还原，`KeyNotRevoked` 给出 key 名，界面提示之后去 API Key 页删掉 |
| `Check` | 漂移（§7.1）：`endpoint`/`secret`/`model` 字段的现值和 applied 比，被删是 `unwired`，被换是 `replaced`；实例连不上或 key 不在 `/keys` 里是 `unreachable`；配置没变但推理地址变了是 `moved`；文件读不出来是 `unknown`。另报主模型已不在实例上（`ModelMissing`，不自动换）和 key 的 `lastUsedAt`（接入有没有生效） |
| `SyncEndpoint` | 推理地址变了：只重写 `endpoint` 字段（和 launch 命令），key、模型不动 |
| `SyncModels` | 模型列表变了：重新生成 `modelList` 字段（含生成器），内容没变时不写；applied 跟着更新，不算漂移 |
| `Detect` | `PATH` 里有 `detect.bin`，或 `detect.dir` 存在；版本用固定的 `--version` 查，最多 5 秒 |
| `MissingDirHook` | 给 `pkg/edit` 的 `MissingDir`：某份声明的 `dirEnv` 变量指定的目录连同上一级都不在了，就不建回来（magpie 的 `appdir.Gone`） |

日志只记 Agent id、文件数、模型和 key 的前缀，不记值（§7.5）。

## 首批 4 个 Agent（W8）

四个都**完全由声明表达**（`internal/desktop/agents/decl`），没有 Agent 专属的 Go 代码；Codex 的模型目录用一个具名生成器。

| Agent | 声明要点 | 依据 |
| --- | --- | --- |
| Claude Code | `~/.claude/settings.json`（`CLAUDE_CONFIG_DIR`），`env` 下的 `ANTHROPIC_BASE_URL`（推理地址，不带 `/v1`）、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL`；`ANTHROPIC_DEFAULT_{OPUS,SONNET,HAIKU,FABLE}_MODEL`、`ANTHROPIC_SMALL_FAST_MODEL`、`CLAUDE_CODE_SUBAGENT_MODEL` 跟随主模型 | magpie `claude.go`；M1 的容器验收 |
| Codex CLI | `~/.codex/config.toml`（`CODEX_HOME`）：`model_provider = "birdie"`、`model`、`model_catalog_json = "{{file:1}}"`，`[model_providers.birdie]` 的 `name`、`base_url`（加 `/v1`）、`wire_api = "responses"`、`experimental_bearer_token`；第二个文件 `birdie-models.json` 是 birdie 独占的模型目录，生成器 `codex-model-catalog` 写每个模型一项（`base_instructions` 是 Codex 自己给目录外模型的指令，openai/codex Apache-2.0；上下文窗口、推理档位、是否接受图片、`effective_context_window_percent` 95、Codex 必需的 `supports_parallel_tool_calls` 等） | magpie `codex.go`、`codexcat` |
| OpenCode | `${XDG_CONFIG_HOME}/opencode/opencode.json`，用户已有 `opencode.jsonc` 时写它（`alt`），`OPENCODE_CONFIG_DIR`；`model = "birdie/{{model}}"`，`provider.birdie` 的 `npm: @ai-sdk/openai-compatible`、`options.baseURL`（加 `/v1`）、`options.apiKey`、`options.setCacheKey`，`models` 用 `modelList` 模板（名字、`limit.context`、`limit.output`） | magpie `agents.go` 的 OpenCode 部分 |
| Antigravity CLI（agy） | `launch` 方式，两个 birdie 独占的文件都在 `~/.gemini/antigravity-cli/`：`birdie.env`（0600，`GOOGLE_GEMINI_BASE_URL`、`GEMINI_API_KEY`）和 `birdie-settings.json`（`modelProvider: gemini`、`model`、`customModelsConfig.customModels`，键是 `birdie/<模型>`，用 `mapKey`）。用户自己的 `settings.json` 不碰。启动命令 `agy --settings <birdie-settings.json> --model birdie/<模型>`；`LaunchLine` 生成先读 env 文件再运行它的一行（POSIX 在子 shell 里 `set -a; .`，PowerShell 逐行设 `env:`），key 不上命令行 | magpie `agy.go`（不写用户的 settings.json：baysonfox 的教训） |

**真实 Agent 验收**（2026-12-07，`test/manual/agents/run-w8.sh`，镜像 `Dockerfile.w8`）：容器里先放一份用户自己的配置，用 `agentwire`（桌面端同一套 `localhost` 代码）接到容器里的 `birdied`（上游是 magpie），让 Agent 跑“运行 calc.js、修两处 bug、再运行”，再断开：

| Agent（版本） | 模型 | 任务 | 接入后 | 断开后 |
| --- | --- | --- | --- | --- |
| Claude Code | `group/claude-sonnet-5-5` | 完成，输出 `5 6` | 没有漂移，`lastUsedAt` 有值 | 逐字节还原 |
| Codex CLI 0.174.0 | `group/gpt-6-luna` | 完成 | 同上 | 逐字节还原，`birdie-models.json` 删掉 |
| OpenCode | `group/gpt-6-luna` | 完成 | 同上 | 逐字节还原 |
| agy | `group/claude-sonnet-5-5` | 完成（照复制出来的启动命令运行） | 同上 | birdie 的两个文件删掉；agy 启动时自己把 `settings.json` 重新排了版，内容不变 |

agy 走 Gemini 模型（`group/gemini-4-neon`、`group/gemini-3-5-flash-lite`）时上游（magpie 背后的账号）返回 403，和 birdie 无关，所以换了一个模型；M1 的验收里这两个模型走通过。

**Codex 断开时的 provider 表**（§7.4 要求开工时核实）：Codex CLI 0.174.0 上，断开（表随 `config.toml` 一起还原掉）之后 `codex exec resume --last` 恢复 birdie 期间的会话，不报“找不到 provider”，而是回到默认的 OpenAI provider（没登录时 401）。所以维持“整表删除，逐字节还原”，没有例外。

**声明表达不了、暂缺的**（记在这里，不硬凑）：OpenCode 每个模型按推理档位的 `variants`（每个档位一项，需要“按档位展开”的模板；OpenCode 2 会自己给 openai-compatible 的模型补 low/medium/high）；agy 按档位重复登记的模型（`<模型>:<档位>` 加 `thinkingLevel`）；Claude Code 的 `/etc/claude-code/managed-settings.json` 优先级更高时的提示。三者都不影响接入和对话。

## 测试

| 测试 | 内容 |
| --- | --- |
| `pkg/agentdecl` | 合法的声明；每种必须拒绝的各一个用例：未知字段（顶层和字段里）、`schema` 太新、未知 `kind`/`connect`/`format`/`protocol`/生成器/模板变量、`{{model.*}}` 出现在列表之外、坏 id、带路径的 `bin`、没有模型字段、重复的键、没有 `secret`、坏 `shape`、坏 `dirEnv`、`{{apiKey}}` 不在 `secret` 里、`secret` 不用 `{{apiKey}}`、多余的 JSON 值；launch 的 `{{file:N}}` 越界 |
| `internal/desktop/agentdecl` | 路径必须拒绝的：含 `..`、绝对路径、未知变量、`~/.ssh`、shell 启动文件、`LaunchAgents`、`systemd`、birdie 的数据目录；`dirEnv` 指到主目录外（非内置拒绝、内置允许、内置也不能进禁区）；符号链接逃逸（加载时拒绝；加载后把目录换成指向外面的链接，`Plan` 时拒绝，外面没有被写）。渲染和试写（端点后缀、密钥打码、`fixed` 原样、试写和实际写入一致、注释保留、数字和数组类型）。四种格式的写入、读回、删除后逐字节还原；`Prune` 保留用户另加的键；TOML 的数字、数组、内联表；坏文件读出 `ErrUnreadable`、写入拒绝且不动；`owned` 0600。加载：id 重复、键冲突、太新、路径越界各自被拒绝而其余照常；确认后生效，内容一变失去确认。`--check-agent` |
| `internal/desktop/localhost` | **W7 的验收**，真实的 `birdied` 加假厂商，测试专用的假 Agent 声明（JSONC 加 TOML 两个文件，没有 Go 代码）：接入（同名旧 key 被清掉、BOM/CRLF/注释保留、用户的厂商 key 被覆盖）、换模型（跟随字段一起变，key 不换，未知模型被拒绝）、**期间没人动过时断开逐字节还原**、接入前不存在的文件被删、key 被吊销；**期间被改过时只去掉 birdie 的键**、用户的密钥放回去；漂移（replaced、unwired、实例离线和 key 被吊销是 unreachable、读不出来是 unknown 且断开不动坏文件）；一次推理请求之后 `lastUsedAt` 有值；**写配置失败时新 key 被吊销**、配置不变；**`stash.json` 读不出来时拒绝断开**；**本地 Daemon 换端口后 `moved`，同步后地址改到新的**、key 和模型不动；加 provider 后模型列表同步、不算漂移；主模型没了时标出来；第三方声明确认前不能接入，确认后接入、换模型、断开，key 名带 `ext-`；Daemon 离线时断开；`MissingDirHook`；检测 |

`internal/desktop/agents`：内置声明都能加载、恰好是这四个；每个 Agent 一份真实格式的配置（Claude Code 带 BOM 和 CRLF、hooks、permissions 和用户自己的厂商 key；Codex 带注释、`[projects]`、`[mcp_servers]`；OpenCode 是带注释和尾逗号的 `opencode.jsonc`），以及“文件不存在”：接入后的每个键、用户自己的键都在、换模型（跟随字段一起）、没有漂移、期间没人动过时逐字节还原（不存在的删掉）；期间用户加了键、Agent 自己换了模型时报 `replaced`，断开后用户的键和加的键都在、birdie 的键没了（docs/m2/02-lessons.md §5 第 4 条）。Codex 的模型目录字段齐全、0600、`CODEX_HOME` 和 `CLAUDE_CONFIG_DIR` 生效。agy 不碰用户的 `settings.json`，`birdie.env` 0600，启动命令不含 key，用一个假的 agy 确认命令真的把两个变量交给了它。故意改坏：去掉 Claude Code 的一个跟随字段、去掉 OpenCode 的 `alt`，对应的测试失败。

故意改坏：断开时不放回快照（`Restored` 为假，测试失败）；接入失败时不吊销新 key（测试列出留下的 key）；`Check` 不比较推理地址（换端口后测试报没有 `moved`）。
