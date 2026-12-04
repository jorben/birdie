# magpie 项目分析（迁移参考）

> 分析对象：<https://github.com/yetone/magpie>，快照 `d953890`（2026-12-03）。
> 目的：birdie 要从 magpie 迁移核心模块，同时甩掉它越来越多的功能和复杂度。这组文档先把 magpie 的结构和功能模块梳理清楚，作为挑选和裁剪的依据。
> 说明：文中路径都相对 magpie 仓库根目录。magpie 自己的设计文档在 `docs/subsystems/*.md`（英文，约 1.9 万行），本文只做提炼，细节去那里查。

## 一句话定位

magpie 是一个**本地 LLM 网关加上 Agent 配置管理器**：

1. 在 `127.0.0.1:3425` 起一个网关，同时提供 OpenAI Chat Completions、OpenAI Responses、Anthropic Messages、Google Gemini（另有 Ollama 兼容等）四种协议，协议之间互相转换。
2. 把用户手上的 API Key、订阅账号（Claude/ChatGPT/Copilot/Gemini…）、插件账号、本地模型汇成一个“池子”，按路由组和策略分配请求，额度用完自动切换。
3. 改写约 95 个 Coding Agent（Claude Code、Codex、Gemini CLI、OpenCode、Pi…）自己的配置文件，让它们走这个网关，断开时原样还原。
4. 外围功能：隐私脱敏、用量/花费统计、会话浏览、资料库（指令/MCP/技能统一下发）、记忆、Artifacts、插件系统、同步备份、局域网共享、远程 magpie 等。

## 规模速览

| 指标 | 数值 |
| --- | --- |
| 语言 / 版本 | Go 1.26.8（单一二进制），GUI 前端为原生 JS（无打包器） |
| 仓库文件数 | 约 12,700 |
| `internal/` 包数 | 约 120 个 |
| 非测试 Go 代码 | 约 64 万行（`internal/`） |
| 测试文件 | 约 5,000+ 个 `_test.go` |
| 最大的几个包 | `gateway` 17.4 万行，`provider` 12.7 万，`agent` 8.3 万，`library` 6.4 万，`gui` 5.1 万（另有 15 MB 前端资源），`sessions` 4.7 万 |
| 单文件之最 | `internal/gateway/gateway.go` 13,399 行，`claude_subscription.go` 8,974 行 |
| 支持的 Agent | 约 95 个 |
| 内置插件 | 14 个（`plugins/`） |

## 技术栈

| 用途 | 依赖 |
| --- | --- |
| 桌面 GUI（托盘、面板、窗口） | `wailsapp/wails/v3`（cgo，平台 WebView） |
| TUI | `charmbracelet/bubbletea`、`bubbles`、`lipgloss` |
| 插件内 JS（网关中间件、Agent 插件、code mode） | `MoeForge/moejs`（纯 Go 写的 JS 引擎，在进程内运行） |
| OpenCode 插件宿主 | Bun（首次需要时下载），通过 `host.js` 走 stdin/stdout 通信 |
| SQLite | `modernc.org/sqlite`（纯 Go），统一经 `internal/sqlitedb` 引入 |
| 配置编辑（保留格式） | `tidwall/jsonc`、`pelletier/go-toml/v2`、`yaml.v3`（vendored 到 `third_party/`） |
| JSON 快读 | `tidwall/gjson` |
| WebSocket | `coder/websocket` |
| 发布产物签名验证 | `sigstore/sigstore-go` |
| 官网 / 云端服务 | `site/`：Cloudflare Workers（`wrangler.jsonc`），负责分享、统计、图标代理 |

## 文档目录

| 文档 | 内容 |
| --- | --- |
| [01-architecture.md](01-architecture.md) | 仓库布局、分层与依赖、运行形态（进程模型）、状态文件、一次请求的完整链路 |
| [02-gateway.md](02-gateway.md) | 网关：HTTP 端点、协议 IR 与转换、模型解析、候选规划、回退、亲和、并发限制、特殊上游 |
| [03-providers-accounts.md](03-providers-accounts.md) | Provider、订阅账号、插件账号、模型目录、路由组、额度与余额 |
| [04-agent-wiring.md](04-agent-wiring.md) | Agent 接入：描述模型、连接/选模型/漂移/断开、stash 还原、WSL |
| [05-plugins.md](05-plugins.md) | 三套插件体系：内置插件运行时（pluginrt）、OpenCode 插件宿主（Bun）、JS 网关中间件（moejs）及扩展点 |
| [06-library-mcp-memory.md](06-library-mcp-memory.md) | 资料库、MCP 路由、内置 MCP 服务器、记忆、Artifacts、技能路由、fast tools |
| [07-privacy-usage-sessions.md](07-privacy-usage-sessions.md) | 隐私脱敏、用量与花费、预算、会话聚合、OTLP |
| [08-ui-cli-ops.md](08-ui-cli-ops.md) | GUI / Web / TUI / CLI，更新、守护进程、同步备份、局域网 / mTLS / 远程 magpie |
| [09-package-index.md](09-package-index.md) | `internal/` 全部包索引（按领域分组，附代码量与一句话说明） |
| [10-migration-notes.md](10-migration-notes.md) | 迁移清单（按 birdie 架构 v11）：哪些移植、哪些参考改造、哪些舍弃，依赖切割点和里程碑顺序 |

## 本地获取源码

```sh
git clone --depth 1 https://github.com/yetone/magpie.git /tmp/birdie-ref/magpie
```
