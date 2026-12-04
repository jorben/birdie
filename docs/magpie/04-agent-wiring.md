# 04 · Agent 接入（internal/agent、internal/edit）

> 设计文档：`docs/subsystems/agent-wiring.md`。
> 规模：`internal/agent` 227 个非测试文件，8.3 万行；`internal/edit` 4.9k 行。

## 1. 职责

让各个 Coding Agent 改走 magpie 网关：**直接改写 Agent 自己的配置文件**（端点、key `magpie-<agent>`、模型），用的是该 Agent 自己的格式。断开时把原值放回去。另外还负责发现本机装了哪些 Agent、检测配置漂移、给 Agent 更新 CLI 版本。

## 2. Agent 描述模型（`agent.go`）

```go
type Agent struct {
    ID, Name, Icon string
    Aliases []string
    Bin  string        // 可执行文件名，用于探测是否安装
    Dir  string        // 配置目录，用于探测
    Path string        // magpie 改写的配置文件
    Plugin string      // 由插件提供时的插件名
    Fields []Field     // 可设置的字段：model、effort、各档位模型……
    Native *NativeConnection
    // 可选钩子：Notice、UA、ListsModels、Sync、Unwire、Join/Joined、Routed、Follow、
    //          Check、LastUsed、Import/Added、Launch、SplitSuffix、ModelAliases、Telemetry…
}

type Field struct {
    Key, Label string
    Get     func() string
    Set     func(string) error        // Set("") = 恢复 Agent 默认并去掉 magpie 的接线
    Options func(cur map[string]string) []Option
    Quiet, Live, CLI, Own bool        // 跟随其他字段 / 网关实时读取无需重启 / 用户自己的设置
    Follows string
}
```

每个 Agent 一个（或几个）源文件，大的有 `dsh.go`（3.9k）、`claude.go`（3.8k）、`codex.go`（3.7k）、`wsl.go`（2.8k）、`claudedesktop.go`、`qwen.go`、`hermes.go`、`omp.go` 等。`All` 列出全部 Agent，再加上 WSL 里的“孪生” Agent。

## 3. 运行链路

| 步骤 | 说明 | 关键符号 |
| --- | --- | --- |
| 连接 Connect | 先把当前值存进 stash（`<id>.connect.was`），再挑一个起始模型（`ConnectHow`：kept / again / joined / remote / magpie / same / alike / default / first），写入端点、key、模型 | `ConnectHow` |
| 选模型 Pick | 选择器里选了 magpie 的模型，Agent 还没连接时会先连接 | `Pick` |
| 记录 | `Apply` 写字段并记到 `applied.json` | `Apply`、`Wired` |
| 提示重启 | Agent 只在启动时读配置的，显示 `Notice` 提醒重启；`Live` 字段不用 | `Notice` |
| 漂移 Drift | 把当前配置和 `applied.json` 比较，结果是 `unwired` / `replaced` / `unreachable` / `proxied` / `bypassed`；`Reapply` 重新写入，`Keep` 接受现状 | `Drift`、`Check`、`Outside` |
| 断开 Disconnect | 先 `Unwire`，再把还指向 magpie 的字段恢复默认，最后从 stash `Restore`；标记为 disconnected，magpie 不会自己再接回去 | `Disconnect`、`stash.go` |
| 跟随 | 端口变了就改写所有已连接 Agent（`Rewire`）；模型不再提供时把 Agent 挪走（`Reseat`） | `OnGateway`、`Reseat` |
| 退出还原 | 可选：退出 magpie 时断开所有 Agent，下次启动重新连接 | `RestoreOnQuit`、`RewireOnStart` |
| 卸载 | `magpie uninstall` 先还原每个 Agent，再删自己的文件 | `internal/uninstall` |

## 4. 保格式编辑（internal/edit）

对 JSON / JSONC、TOML、YAML 做**最小改动**：只改指定的 key，注释、顺序、缩进保持原样，写入是原子的。这是“改别人配置文件”这件事能被用户接受的前提，**迁移时值得原样保留**。

## 5. 其他机制

- **Codex 模型目录**：给 Codex 写 `model_catalog_json`，包括上下文窗口、压缩阈值、官方 instructions、Ultra 档位等（`internal/codexcat`）。
- **只读环境变量的 Agent**：提供 `Launch` 命令，例如 `magpie agy run`、`claude-magpie`（Claude Code 和用户自己的账号并行使用）。
- **插件声明的 Agent**：插件 `package.json` 里的 `magpie.agent` 模块描述配置位置和格式，由 `internal/agentplug` 在 moejs 里执行。
- **WSL**：Windows 上探测运行中的 distro，把其中的 Agent 变成 `<id>@wsl:<distro>`，经 `\\wsl.localhost` 改写（`wsl.go`、`internal/wslrun`）。
- **Claude Desktop 隔离**：`desktopiso` 生成一个用独立数据目录启动 Claude Desktop 的 app，不影响用户本来的 Desktop。
- **CLI 版本与更新**：显示每个 Agent CLI 的版本，按当初的安装方式更新（`cliupdate.go`）。
- **长对话 / 压缩参数**：按 Agent 设置压缩阈值、上下文窗口、prompt cache TTL；`internal/tune` 用用户自己的历史调用回放，算出最省 token 的设置。
- **Agent 遥测开关**：写入各 Agent 文档里的遥测关闭项。

## 6. 迁移关注点

> 以下是初版（2026-12-03）的判断。按架构 v11 重新评审后的结论以 [10-migration-notes.md](10-migration-notes.md) 为准。

- Agent 数量多（约 95 个），每个都有各自的格式和版本差异。建议先只迁 Claude Code、Codex、Gemini CLI、OpenCode 等少数几个，把 `Agent`/`Field` 抽象和 stash / applied / drift 机制原样搬过来。
- `agent` 依赖了 `gateway`（取地址和 token 规则），迁移时建议抽出一个很小的 `gatewayinfo` 接口，切断这个反向依赖。
