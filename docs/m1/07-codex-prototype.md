# W12：Codex 插件原型的核实笔记与接口问题清单

> 日期：2026-12-06。原型在本机的独立仓库 `~/Documents/Codespace/birdie-plugin-codex`（module `github.com/jorben/birdie-plugin-codex`，私有仓库 github.com/jorben/birdie-plugin-codex，不发布），只依赖 `pkg/plugin` v0.1.0。账号是 05 号笔记里同一个 ChatGPT Plus 个人账号。验收用的数据目录在 `/tmp` 下，结束后已删除；屏幕和本文不出现任何 token、授权码或完整的邮箱。

## 1. M1 完成标准第 3 条：已通过

“`birdie-build` 能编进 Codex 插件原型，并完成一次新授权和一次对话”，实测步骤：

1. `birdie-build --birdie <本地 birdie> --with github.com/jorben/birdie-plugin-codex=<本地原型> --accept-community-plugins=yes`。`go version -m` 里有插件模块，主 module 和 `pkg/plugin` 都 `=>` 到本地；`birdied version` 报 `custom`。
2. 启动后插件是 `unconfirmed`，启动日志提示确认命令；`birdied plugins confirm github.com/jorben/birdie-plugin-codex@(devel)` 确认后变成 `ready`。
3. **设备码授权：没走通。** `deviceauth/usercode` 照常返回用户码（`MDE0-…`），但用户在网页上输入时，ChatGPT 提示这个账号没有启用设备代码登录。见 §2 第 1 条。
4. **浏览器授权（paste）：通过。** Daemon 生成授权地址，在本机浏览器里打开；用户登录后复制回调地址，交给 `POST /accounts/authorize/{authId}/paste`。账号变成 `ready`：
   - `RefreshAfter` 是 9 天后，取自厂商给的 `earliest_refresh_at`；
   - 模型列表拿到 6 个：`gpt-6.1-terra`、`gpt-6.1-sol`、`gpt-6-astra`、`gpt-6-sol`、`gpt-6-luna`、`gpt-5.6-luna`；
   - `accounts.json` 里只有 `enc:v1:` 密文，日志里没有 token。
5. **对话**，都用 `codex/gpt-6-luna`、推理档位 low：
   - Responses 客户端，流式，原样转发：回复 “Hello, birdie!”；
   - Anthropic 客户端，非流式，经 Responses 转换：回复 “pong”，`stop_reason: end_turn`；
   - 修完 §2 第 2 条以后又试了一次 Anthropic 客户端的流式请求，事件完整，回复 “pong”。
   - 用量记录都有 `account`，不计价；输入约 3,470 token，其中 3,328 命中缓存，基本都是后端要求的 instructions。
6. 用同一个数据目录重启 Daemon 后，确认记录和账号都在，凭证照常解密，请求照常成功。

**没有实测的**：

- 真实厂商上的刷新：refresh token 的轮换在 05 号笔记里用脚本测过，原型的 `Refresh` 只对假厂商测过。access token 有 10 天，等不到它过期。
- Team 账号的 `Subject`。
- 设备码走完全程：要在账号的安全设置里开启设备代码登录后再试。

## 2. 实测发现的问题

1. **设备码要求账号开启“设备代码登录”**。`usercode` 接口不会因此报错，用户输入设备码时才被拒绝，插件和 Daemon 都看不到原因，只能等到 15 分钟过期，或者用户在界面上取消。处理：插件的授权方式说明里写明这个前提，并建议改用浏览器授权。计划里“`paste` 必备、`device` 只是补充”（D35）这条再次得到印证。
2. **Codex 后端的流式回复不带 `Content-Type: text/event-stream`**（Go 的客户端看到的是空值）。网关原来按 `Content-Type` 判断是不是 SSE，于是：
   - 原样转发时把它当成普通的流复制过去，**用量记成 0**，回给客户端的类型是 `text/plain`；
   - 转换时会把 SSE 当 JSON 解析，**Anthropic 客户端的流式请求会失败**。

   修复（两边都改）：
   - 网关：客户端要流式、回复又不是 `text/event-stream` 时，看第一个非空白字节，不是 `{` 或 `[` 就当作 SSE。只等第一块数据，不会卡住流。测试 `TestUntypedEventStream`，人工去掉这个判断后它报错；
   - 插件：流式回复补上 `Content-Type`。原型的假后端现在也不带这个头，`plugintest.Flow` 本来就检查它。
3. **后端多了一些事件和字段**：`response.metadata`（内容审核的元数据）、用量里的 `cache_write_tokens` 和 `cache_write_tokens_details`。网关的 Responses 解码器跳过不认识的事件，原样转发时照转，都不影响结果。缓存写入的 token 没有记进用量，订阅不计价，暂时不处理。

## 3. `pkg/plugin` 接口问题清单（给 v0.2 的输入）

按影响排序。v0 不承诺兼容，改动在 M3 正式插件之前做，**改了就打 `pkg/plugin/v0.2.0`**（§9.4）。

| # | 问题 | 现在的做法 | 建议 |
| --- | --- | --- | --- |
| 1 | 只会流式回复的厂商遇到非流式请求，每个插件都得自己把 SSE 攒成完整回复（原型写了约 50 行） | 插件在 `Do` 里攒 | 宿主来做：`Request.Stream` 为 false 而 `Do` 回了 SSE 时，宿主按插件声明的协议解码再渲染。网关本来就有这四种协议的流式解码器（`wire`），比每个插件各写一遍可靠 |
| 2 | `Do` 回复的 `Content-Type` 要求没写进文档，原型一开始就踩了 | 网关加了判断，插件补了头 | 在 `Plugin.Do` 的注释里写明：流式回复是 `text/event-stream` 的 SSE；`plugintest` 已经检查 |
| 3 | `plugin.Model` 的元数据（显示名、上下文、推理档位）宿主没有保存，账号只记模型 id，`/models` 里插件模型的元数据只能靠 models.dev 目录去猜，而 Codex 的模型目录里常常查不到 | 丢弃 | 宿主把 `plugin.Model` 整个存进账号，`/models` 优先用它；多个账号的同一模型取第一个 |
| 4 | 插件要按账号缓存厂商数据（Codex 每个模型要求的 instructions），只能放内存，靠 `Credential.Account` 当键；重启后在第一次请求时现拉，多一次往返 | 内存里按账号缓存 | 暂时够用。如果 M3 的其他插件也需要，再考虑在 `Host` 上加按账号的小型键值存储，或者允许插件更新 `Credential` 之外的、不加密的账号元数据 |
| 5 | 设备码授权失败的原因（账号没开设备代码登录）插件拿不到，后台一直轮询到过期 | 授权方式的说明里写前提 | 不改接口。桌面端（M2）在设备码等待界面上常驻“改用浏览器授权”的入口，并调 `DELETE /accounts/authorize/{authId}` |
| 6 | 从本地路径编进来的插件，版本是 `(devel)`，确认命令要写 `@(devel)`，shell 里要加引号；`BIRDIE_TRUSTED_PLUGINS` 也一样 | 能用 | 文档里写明；或者 `birdied plugins confirm` 允许只写模块路径，确认正在运行的那个版本 |
| 7 | 宿主给插件的 `Request.Header` 只有几个固定的头 | 原型不需要客户端的头，按自己的需要设头 | 不改。Codex 的会话头（`session-id`、`thread-id`）插件从 `prompt_cache_key` 自己算 |
| 8 | `Credential.RefreshAfter` 和 `earliest_refresh_at` 对得上，但宿主分不清“为什么刷新”，插件只能自己用 `RefreshAfter` 推断（Codex 的 `refresh_reason`） | 插件推断 | 不改。宿主的刷新只有两种原因，插件推断得出来 |

**没发现问题、可以保持的**：`Subject` / `Account` 的分工；`ParseCallback` 的 `state` 和 `iss` 检查（真实回调地址带 `iss`，校验通过）；统一错误码；`ErrUnauthorized` 加 401 重试；刷新不随请求取消；`AuthStart.ExpiresAt`；`Info` 全部是数据。

## 4. 原型和 M3 正式插件的差距

- **User-Agent**：系统版本号写的是固定的 `Mac OS` / `Linux` / `Windows`，magpie 会执行系统命令取版本号。后端目前不检查这一项。
- **Codex 版本号**：固定为 `0.159.0`。后端按它决定列出哪些模型，新模型可能要更新的版本号才会出现；magpie 会读本机 Codex 的版本，birdie 按 D20 不读本机任何 Agent 的东西，所以正式插件要提供一个设置项，或者随插件发版更新。
- **没做的**：额度（`Quoter`，后端的 `/wham/usage`）、429 `usage_limit_reached` 原样返回给 Codex 客户端（magpie `codex_out_reply.go`）、工具名的清理（magpie `codex_names.go`）、`text.verbosity` 等次要字段。
- **删除账号**：Daemon 只能删掉本地凭证，厂商那边的会话还在（05 号笔记 §2）。这次验收新建的会话，可以在 ChatGPT 的安全设置里退出。
