# M1 验收笔记

> 2026-12-06。对照 [01-plan.md](01-plan.md) §1.1 的四条完成标准和 §11 的工作包。设计见 [../subsystems/](../subsystems/README.md)。

## 1. 完成标准

| # | 标准 | 状态 | 依据 |
| --- | --- | --- | --- |
| 1 | 手动配置 Agent 后能用：把网关地址和 API Key 写进 Claude Code、Codex 等 Agent 的配置，能正常对话，包括流式输出和工具调用 | **部分完成：缺真实 Agent 的验收** | 已经验证的：<br>• 协议转换矩阵：4 种客户端协议 × 4 种上游协议 × 流式/非流式，带推理和工具调用的两轮往返（`TestMatrix`）；<br>• e2e 全流程：真实的 `birdied` 进程，四种协议各发一次，查用量（`TestInferenceFullFlow`）；<br>• 真实上游：ChatGPT Codex 后端经插件，流式、非流式和跨协议的对话都成功（[07](07-codex-prototype.md)）。<br>还缺的：用真实的 Claude Code、Codex、Gemini CLI 走一遍。这台机器上没有安装这些 Agent，也没有厂商的 API Key，步骤见 [06-gateway-acceptance.md](06-gateway-acceptance.md) |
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
| W5 | 推理面 G1–G3 | 代码和自动化验收完成，缺真实 Agent | [gateway.md](../subsystems/gateway.md)、[06](06-gateway-acceptance.md) |
| W6 | 路由 G4–G6 | 完成 | [routing.md](../subsystems/routing.md) |
| W7 | 路由组 | 完成 | [groups.md](../subsystems/groups.md) |
| W8 | 模型目录 | 完成 | [providers-catalog.md](../subsystems/providers-catalog.md) |
| W9 | 用量 | 完成；W13 补上保留期 | [usage.md](../subsystems/usage.md) |
| W10 | 插件宿主 | 完成；`pkg/plugin/v0.1.0` 已打 tag | [plugins.md](../subsystems/plugins.md) |
| W11 | 构建工具与发版流程 | 完成；发版检查要等主仓库第一次打 tag 才会运行 | [build.md](../subsystems/build.md) |
| W12 | Codex 原型 | 完成；私有仓库 `jorben/birdie-plugin-codex` | [07](07-codex-prototype.md) |
| W13 | 收尾 | 完成，见下 | 本文 |
| W14 | 桌面端技术验证 | 完成（有手动项待补） | [02](02-desktop-spike.md) |

W13 做了什么：

- **`/settings`**：计划 §8.2 有这个接口，但之前没有工作包认领。内容是 `firstByteTimeout` 和用量保留月数，见 [settings.md](../subsystems/settings.md)；后者同时给账本补上了保留期清理。
- **e2e 全流程**（计划 §10）：`TestInferenceFullFlow` 用真实进程走完“生成管理 header → 添加 provider → 签发 key → 四种协议各发一次 → 查用量”，并验证 SIGTERM 时进行中的推理流正常结束。把优雅退出故意改坏后，这个测试会报错。
- **curl 走查脚本**：`test/manual/curl-walkthrough.sh`。
- **文档**：子系统文档的索引、本文；LESSONS 待办的 8 条全部标为已落实。
- **`THIRD_PARTY_NOTICES`**：已经覆盖 magpie 移植的包和 models.dev 快照，没有新增的第三方代码。主 module 仍然没有第三方依赖。

## 3. 还要人工完成的

| 事项 | 需要什么 | 步骤 |
| --- | --- | --- |
| 真实 Agent 验收（完成标准第 1 条） | Claude Code、Codex、Gemini CLI，以及至少一个厂商的 API Key；或者用 Codex 插件账号作上游 | [06-gateway-acceptance.md](06-gateway-acceptance.md) 的四项 |
| W14 的手动项 | 三个平台的真机 | [02-desktop-spike.md](02-desktop-spike.md) |
| Codex：Team 账号的 `Subject`、设备码的完整流程、真实厂商上的刷新 | Team 账号；在账号的安全设置里开启设备代码登录 | [07](07-codex-prototype.md) §1 |
| 退出验收时新建的 ChatGPT 会话 | ChatGPT 的安全设置 | — |

## 4. 已知的限制（带进 M2 / M3）

- 请求体不支持 zstd 压缩，返回 415。
- `count_tokens` 在上游不支持时用粗估算。
- 失败分类的关键词只用测试样例验证过，各家厂商的真实措辞要在使用中校正。
- `build/Dockerfile`、Docker 镜像在 M3。
- `pkg/plugin` 的接口问题清单（[07](07-codex-prototype.md) §3）留给 v0.2。
- 主仓库还没有打过发版 tag，发版检查（`release check`）没有真正运行过。

## 5. 怎么重新验收

```sh
go vet ./... && go test -race ./... ./test/fakeplugin/...   # 全部自动化测试，含 e2e
(cd pkg/plugin && GOWORK=off go test ./...)
GOWORK=off go build ./...
# 对一个运行中的 birdied 跑 curl 走查（参数见脚本开头）
sh test/manual/curl-walkthrough.sh
```
