# 01 · 整体架构

## 1. 仓库布局

```
magpie/
├── main.go                 # 入口：只调 cli.Main(version)，并 import plugins/all 注册内置插件
├── internal/               # 全部业务代码，约 120 个包（见 09-package-index.md）
├── plugins/                # 14 个内置插件（可开关），每个只有几十行，靠 pluginrt 注册
│   └── all/all.go          # 汇总 import，只有 main.go 引用它
├── third_party/            # vendored 的 jsonschema、yaml.v3（打过补丁）
├── native/privacy-filter/  # 本地隐私模型的 C++ 服务（pf-serve.cpp + CMake）
├── build/                  # 构建工具：assetpack（前端打 zip）、conpty、图标、macOS 内存 overlay、分片测试脚本
├── site/                   # usemagpie.ai：Cloudflare Worker（分享、统计、图标代理、文档、install.sh）
├── docs/
│   ├── reference.md        # 用户向完整参考（33.5 万字符）
│   ├── subsystems/*.md     # 20 份子系统设计文档（开发者向，最权威）
│   └── code-standards.md, contributors.md, integrating.md ...
├── LESSONS.md              # 历次合并代码踩过的坑及规则（99 KB）
├── AGENTS.md               # 给编码 Agent 的约定（订阅迁移到插件的规则等）
├── Makefile / Dockerfile   # 构建：build（GUI）、cli（nogui，CGO_ENABLED=0）、release
└── .github/workflows/      # test、release、docker、privacy-filter 等
```

构建标签：
- `production`：正式构建；`gtk3`：Linux 用 GTK3 + WebKitGTK 4.1
- `nogui`：纯终端版（无 Wails/cgo，可交叉编译，Android/Termux 用这个）
- `packedassets`：前端资源打成一个 zip 嵌入
- `grpcnotrace`：瘦身（sigstore 间接引入 gRPC）

## 2. 分层与依赖方向

从各包的 import 关系可以看出大致分层（下层不依赖上层）：

```
┌───────────────────────────────────────────────────────────────────┐
│ 入口层     main.go → internal/cli（全部子命令）                      │
│            ├─ internal/gui   （Wails 托盘/窗口 + /api/* JSON API）   │
│            └─ internal/tui   （bubbletea）                          │
├───────────────────────────────────────────────────────────────────┤
│ 应用层     library（指令/MCP/技能下发）  profile  backup/davsync      │
│            memory  artifact  sessions  usageapi  settingsapi        │
├───────────────────────────────────────────────────────────────────┤
│ Agent 层   internal/agent（约 95 个 Agent 的配置描述与改写）          │
│            agentplug（插件声明的 Agent）  codexcat  desktopiso ...   │
├───────────────────────────────────────────────────────────────────┤
│ 网关层     internal/gateway（HTTP 服务、协议转换、路由、回退）        │
│   扩展点   gwmw（中间件/脱敏）routes（路由策略）gwtool（工具）         │
│            gwbudget（预算）usage.Observer（观察者）                   │
├───────────────────────────────────────────────────────────────────┤
│ 上游层     internal/provider（provider/账号/插件账号/路由组/额度）    │
│            internal/plugin（Bun 宿主跑 OpenCode 插件）               │
│            middleware（moejs 跑 JS 中间件）                           │
├───────────────────────────────────────────────────────────────────┤
│ 基础层     settings  catalog（models.dev 模型目录）  edit（保格式编辑）│
│            usage  redact/pii/masking  access（网关 key）  netproxy    │
│            appdir  filelock  lastgood  steady  proc  lazyre ...       │
└───────────────────────────────────────────────────────────────────┘
          插件 plugins/* 只 import 内核；内核从不 import 插件
          （测试 TestPluginsImportOnlyCore 保证这一点）
```

几个值得注意的依赖事实：
- `provider` 不依赖 `gateway`；`gateway` 依赖 `provider`。
- `agent` 反过来依赖 `gateway`（要拿网关地址、token 规则等），`library` 依赖 `agent` 和 `gateway`。
- `gui` 几乎 import 了所有包，它是最大的“胶水”。
- `routes`、`gwmw` 这类扩展点包极小，几乎没有依赖，是比较干净的切割点。

## 3. 运行形态（进程模型）

同一个二进制，不同子命令决定形态（`internal/cli/main.go`）：

| 命令 | 形态 | 是否起网关 |
| --- | --- | --- |
| `magpie` / `magpie app` / `gui` | 桌面窗口 + 托盘（Wails） | 是（`gateway.Serves="app"`） |
| `magpie tray` | 只有托盘 | 是 |
| `magpie panel` | 菜单栏面板 | 是 |
| `magpie web` | 在浏览器里开同一套 UI（无 WebView） | 是 |
| `magpie serve` | 无界面服务（Docker、服务器、systemd/launchd） | 是 |
| `magpie tui` | 终端 UI | 是 |
| `magpie <agent> <model>`、`provider add` 等 | 一次性 CLI 命令，改文件后退出 | 否，必要时通知正在运行的网关 |
| `magpie mcp <x>`、`claude-tui-helper`、`run-code-helper`、`tui-helper` 等 | 给 Agent 或网关用的内部辅助进程（stdio MCP、PTY 驱动、代码沙箱） | 否 |

要点：
- **一台机器上只有一个网关进程**。更新时用 `internal/handoff` 把监听 socket 交给新版本，端口不中断。
- 配置都在文件里，多个 magpie 进程靠 `filelock` 加跨进程锁，网关通过文件监听（`KeepFresh`）或信号感知 CLI 做的改动。
- `daemon` 包把 `magpie serve` 装成 systemd user unit 或 launchd agent；`autostart` 负责登录后自动起托盘版。

## 4. 状态文件（`~/.config/magpie`，故意保持平铺）

| 类别 | 文件 |
| --- | --- |
| 用户设置 | `settings.json`、`providers.json`（含 key，0600）、`profiles.json`、`library.json` + `library/`、`plugins.json` + `plugins/`（npm 包）、`plugins.yml`（内置插件开关）、`caller-keys.json`（发给其他客户端的网关 key） |
| 账号与登录 | `logins.json`（magpie 内登录的订阅账号）、`plugin-auth.json`（插件登录，OpenCode `auth.json` 格式）、`mcp-signins.json`、`cli-identity.json`、`redact.key`（脱敏占位符密钥） |
| 对 Agent 的改动记录 | `stash.json`（被替换前的值，断开时还原）、`applied.json`（magpie 最后写入了什么，用于检测漂移）、`migrations.json` |
| 网关运行数据 | `usage.jsonl`（每请求一行）、`routing/<date>.jsonl`（路由决策历史）、`affinity.json`（会话→账号粘滞）、`rests.json`（账号/key 的冷却）、`served.json`、`quotas.json`、`quota-history.json`、`balance-history.json`、`vision-cache.jsonl` 等 |

缓存放在 `~/.cache/magpie`（models.dev 目录、Bun、下载的 Claude Code、本地模型等）。旁边有 `data/` 目录或 `.portable` 文件时进入便携模式（`internal/appdir`）。
写入安全：`filelock`（跨进程锁）、`lastgood`（保留上一份好的状态文件，防断电写坏）、`steady`（处理 Windows 上 rename 的竞态）。

## 5. 一次请求的完整链路（以 Claude Code → 网关 → 某 provider 为例）

```
Claude Code ──POST /v1/messages (Authorization: magpie-claude)──▶ gateway.Handler
   │
   ├─ handle(proto)：有界读取请求体（解 gzip/zstd），取 model
   ├─ agentOf：按路径 / token(magpie-<agent>) / User-Agent 认出是哪个 Agent
   ├─ serveAgent：建会话身份 → 异步请求钩子（Bun）→ gwmw.Agent 中间件链（JS 中间件）
   └─ serve：
        ├─ 脱敏（gwmw.Masker，开启时 fail-closed）
        ├─ 网关 key 权限（模型白名单、禁用模型、预算 gwbudget）
        ├─ 模型解析：Claude 档位替身、路由组 group/<id>、auto/<model>、子 Agent 模型替换、effort 处理
        ├─ 规则：意图分类器（小模型判断这一轮）、按文件夹/Agent/时间/条件选成员
        ├─ 候选规划：planGroup / plan → 每个 key/账号一个候选 → routes.Strategy 排序
        │         → 过滤冷却、额度上限、并发上限（lanes）、亲和（affinity）
        ├─ 候选循环：attempt(候选) 经 holdWriter 先压住回复
        │     ├─ 需要时把 IR 翻译成上游协议（Chat/Responses/Anthropic/Gemini）
        │     ├─ 特殊上游：Claude 订阅（驱动本机 claude）、ChatGPT/Codex 后端、Copilot、插件 fetch
        │     └─ 未发出任何内容前失败 → 记冷却(rest) → 下一个候选
        ├─ 成功：把上游流翻译回 Agent 的协议，流式写回；脱敏值换回
        └─ 记账：usage.jsonl、路由 trace、观察者（OTLP）、配额/亲和更新
```

细节见 [02-gateway.md](02-gateway.md)。
