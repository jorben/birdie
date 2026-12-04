# 06 · 资料库、MCP、记忆与 Artifacts

> 设计文档：`library.md`、`mcp-router.md`、`skill-router.md`、`memory.md`、`artifacts.md`、`plugin-tools.md`、`fast-tools.md`。

## 1. 资料库 Library（internal/library，6.4 万行）

**写一次，按每个 Agent 的格式下发**：
- 指令（instructions，即 AGENTS.md / CLAUDE.md 这类文件）
- MCP 服务器
- 技能（skills）
- Hooks、子 Agent（subagents）、斜杠命令、规则（rules）、环境变量
- 第三方工具：RTK（压缩 shell 输出的 CLI）、billion-context 插件、Pi 的扩展与包管理

原则：magpie 只删自己写进去的内容，用户自己写的保持不动（`Applied` 记录写过什么）。
数据源：`library.json` + `library/` 目录（指令文本、技能目录）。
模块分布（文件前缀）：`mcp*`（27）、`skill*`（22）、`project*`（12，项目级）、`rtk*`（9）、`market*`（8，市场）、`plugin*`、`subagent*`、`hooks*`、`env*`、`desktop*`、`wsl*`。
分享：`internal/libshare` 把规则和指令分享到 usemagpie.ai。

## 2. MCP 相关

| 能力 | 说明 | 源码 |
| --- | --- | --- |
| MCP 路由（Hub） | 打开后每个 Agent 只看到一个名为 `magpie` 的 MCP 服务器（`/mcp/magpie/hub/<agent>`），由它转发给资料库里勾选的服务器；工具超过 10 个时改成 `find_tools` 按需检索，节省上下文；支持 code mode（`run_code`，在独立进程的 moejs 中执行，`internal/coderun`） | `library/mcp_hub.go`、`gateway/hub_mcp.go` |
| 远程 MCP 的 OAuth | magpie 统一登录 Notion、Neon、Supabase 这类需要 OAuth 的远程 MCP，token 存在 `mcp-signins.json`，网关 `/mcp/<name>` 带 token 转发 | `internal/mcpauth`、`gateway/mcp.go` |
| 内置 MCP 服务器 | 搜索（`web_search`/`web_fetch`）、识图、记忆、会话、设置（`settingsmcp`）、Artifacts、生图（`imagemcp`）、浏览器（`browsermcp`）、插件工具（`/mcp/magpie/tools`）；同时提供 HTTP 和 stdio（`magpie mcp <x>`）两种形式 | `gateway/*_mcp.go`、对应 `internal/*mcp` 包 |
| 网关 key 的 MCP 权限 | key 可以限定只能用哪些服务器和工具 | `access/mcp.go`、`gateway/mcp_key.go` |

## 3. 技能路由（Skill router）

开启后每个 Agent 的 skills 目录里只放一个 `magpie-skills`，它的 SKILL.md 列出所有勾选的技能和路径，Agent 需要时再去读具体的那个。效果是 prompt 里只占一条技能描述。相当于技能版的 MCP 路由。

## 4. 记忆 Memory（internal/memory、memdistill、memembed、claudemem）

- 所有 Agent 共享的记忆：在 Claude Code 里说过的偏好，第二天 Codex 也知道。
- 存储：配置目录下的 `memory/`，**一条记忆一个 Markdown 文件**，带作用域（全局、项目、Agent）、类型、标签、来源。
- 读写有三条路：记忆 MCP 服务器；写进被勾选 Agent 指令文件里的摘要（digest）；资料库的 Memory 页。
- `memdistill`：让模型读已结束的对话，提取值得记住的内容，先作为“待审核”的候选。
- `memembed`：本地多语言向量模型（MiniLM int8 ONNX），语义检索和关键词排序融合。
- `claudemem`：只读导入 claude-mem 插件的 SQLite 数据。

## 5. Artifacts（internal/artifact，4.6k 行）

Agent 给用户做的页面（报告、图表、小应用），保存在本机并保留所有版本，网关在 `/a/<id>/` 的沙箱里提供访问。任何支持 MCP 的 Agent 都能发布。窗口里对应 Work › Artifacts。可以分享到 usemagpie.ai。

## 6. Fast tools（internal/fasttools）

专门给 Antigravity（agy）用的 stdio MCP 插件：`batch_search`、`read_slices`、`apply_edits`、`run_checks`，把多轮操作合成一次调用。

## 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- 资料库本质上是“又一套 Agent 配置改写”，跟 `agent` 包结构相同、规模相当。建议在 Agent 接入稳定之后再考虑，或者只保留“MCP 服务器下发”这一项。
- MCP Hub、记忆、Artifacts、Fast tools 都是增值功能，可以放进二期，或者干脆做成插件。
