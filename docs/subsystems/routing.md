# 子系统：路由（候选、回退、冷却、亲和、并发）

> 代码：`internal/daemon/routing`（状态），`internal/daemon/gateway/route.go`（主循环）、`forward.go`（一次尝试）、`pulse.go`（心跳）。依据：[M1 计划](../m1/01-plan.md) §7.3、§7.4 G4–G6、§7.6、§7.7。路由组和 `auto/<model>` 见 [groups.md](groups.md)：它们的候选是所有成员的所有 key，走下面同一条链路。

## 主循环

```
解析模型名：一个或多个目标（路由组、auto/<model> 的成员）
 → 候选：每个目标的每个可用 key（本地模型没有 key 时一个空候选）
 → 上游请求体：每个目标第一次用到时准备一次，之后复用
 → 排序：策略 → 亲和的 key 提到最前（它没在冷却时）→ 冷却中的排到最后
 → 依次尝试：
     先找有空位的候选；都满时在排第一的上排队（最多 queueWait）
     成功：清掉它的冷却，记亲和；先前推迟的冷却补记
     失败且还没写出内容：分类，按需记冷却，换下一个
     失败但已经写出内容：按协议的错误事件结束流
 → 全部失败：最后一次失败写给客户端（原样转发时是上游原文）
 → 记路由 trace，推 SSE route
```

每次尝试记一条用量，同一请求的多次尝试共用 `routeId`。

## 失败分类和冷却

**只在确认失败后**才读回复体来分类，不为了分类去读成功的回复。

| 分类 | 条件 | 冷却 | 换候选 |
| --- | --- | --- | --- |
| `auth` | 401、403 | 阶梯 30m → 2h → 8h → 1d → 3d → 1w | 是 |
| `credit` | 402，或错误里说了余额 | 同上 | 是 |
| `quota` | 429 且说了额度 / 用量上限 | `Retry-After`（最多 1 天），没说时 15m | 是 |
| `rate` | 其他 429 | `Retry-After`（最多 1 小时），没说时 1m 起翻倍、最多 30m；安静 30 分钟后重新计数 | 是 |
| `overloaded` | 529、说了 overloaded 的 503、流里的 `overloaded_error` | 30s（`Retry-After` 最多 1m） | 是 |
| `server` | 其他 5xx、连不上、断流、停滞 | 30s 起翻倍，最多 10m | 是 |
| `invalid` | 400、404、413、422…… | 不冷却 | **否**：请求本身的问题，换 key 也一样 |
| `timeout` / `canceled` | 首字节超时 / 客户端走了 | 不冷却 | 否 |

规则：

- **阶梯**：冷却结束后又是 `auth` / `credit`，就上一级；成功一次清零。
- **`server`、`overloaded` 先不记冷却**：同一请求换了 key 成功了，说明是先失败的那个 key 的问题，才补记；所有 key 都失败，一个都不记，因为是上游或请求的问题（LESSONS §6 第 5 条）。
- **冷却中的 key 排到最后，不是剔除**：其他都失败时仍会尝试。所以 provider 只有一个 key 时，用户每次看到的都是上游的真实错误。
- **状态文件**：冷却和阶梯位置写在 `state/rests.json`，读失败时当作空。结束超过 30 天的记录从文件里删掉。
- **管理 API**：
  - `GET /api/v1/rests`：全部记录，冷却中的在前；
  - `DELETE /api/v1/rests/{provider}/{keyId}`：立即结束冷却，阶梯位置也清零。用于补了余额、换了 key 之后。

## 策略

| `routing` | 排序 |
| --- | --- |
| `order`（默认） | 按 key 的列表顺序 |
| `rotate` | 每个请求从下一个 key 开始（按 provider 计数） |
| `smart` | 依次比较：进行中的请求数少的、最近失败少的（10 分钟半衰期）、首字耗时短的（指数移动平均）；都相同时按列表顺序。订阅额度相关的部分是 M3 |

## 亲和（§7.7）

**会话标识**按顺序取：

1. 客户端自己的会话头：`x-claude-code-session-id`、`session_id`、`x-opencode-session`、`x-session-id`；
2. `X-Birdie-Session`；
3. 都没有时，用对话开头的哈希：system / instructions，加上第一条用户消息。Chat 和 Responses 的 system、developer 消息算进开头。

**亲和的键**是调用方 key 的 id 加会话标识，不同调用方之间不共享。

**记录**：成功后记下回答的 key 和成员（`<provider>/<model>`），路由组里同一个对话粘在同一个成员上。保留 24 小时、最多 1 万条，改动后最多 30 秒写一次 `state/affinity.json`，退出时写完。

**效果**：亲和的 key 没在冷却时排在最前，trace 里记 `affinity: kept`。所以同一个对话即使在 `rotate` 下也粘在同一个 key 上。

## 并发和排队

- 每个 key 的上限是 `maxConcurrency`（0 表示不限）。
- 都满时，在排第一的候选上排队：
  - 排队的已经有 `queueLimit` 个（0 表示不限）时立即放弃；
  - 最多等 `queueWait`（没设时 30 秒）。
- 等不到时返回 429（`Retry-After: 1`），trace 里记 `busy`。
- 首字节前的等待上限也管住排队的时间。
- `GET /api/v1/concurrency` 返回进行中和排队的请求数，桌面端升级本地 Daemon 时据此等空闲（D32）。

## holdWriter

确认上游正常之前，不向客户端写任何东西，所以出第一段内容之前的失败都能换候选：

- **原样转发的流**：先攒着上游的事件（注释、心跳也攒着），等到第一个不是错误的数据事件才写出。第一个事件就是错误（Anthropic 的 `error` 事件、Chat 的 `{"error":…}`、Responses 的 `response.failed`）时，算作失败。
- **转换的流**：先攒着 IR 事件，出现第一段内容，或者回复结束，才写出。
- **非流式**：整个回复读完才写，本来就不受影响。
- **写出结束标记就算完成**：原样转发时，结束标记（`[DONE]`、`response.completed` / `response.incomplete`、`message_stop`）一写给客户端，这次尝试就按成功记，不再等上游关连接。客户端收到结束标记就断开是正常的。
- **没有结束标记就断了的流**：Chat 的 `[DONE]`、Anthropic 的 `message_stop`、Responses 的 `response.completed` 没来，算作断流（Gemini 没有结束标记）。

## 心跳、停滞、首字节前的等待上限（§7.6）

- **心跳**：开始输出后，15 秒没有新内容就插一个心跳。Anthropic 发 `event: ping`，Chat、Responses 发 SSE 注释 `: ping`；Gemini 的流（JSON 数组和 `alt=sse` 都是）不发：Antigravity CLI 碰到注释行就报错，Google 自己的流也没有注释。心跳只插在事件之间。
- **首字节前的等待上限**：流式请求从收到到开始输出，包括排队、换候选、等响应头，最多等 `--first-byte-timeout` / `BIRDIE_FIRST_BYTE_TIMEOUT`，默认 55 秒，0 表示不限。超过时中止当前的尝试，不再换候选，返回 504。非流式请求不受它约束。也可以用 `PUT /settings` 改，改了立即生效（[settings.md](settings.md)）。
- **上游停滞**：流式请求 5 分钟收不到一个字节就中止这次尝试，计时从发请求开始；没写出内容时换候选。
- **HTTP/2 ping**：出站连接 15 秒没有帧就发 ping，再 15 秒没回应就关掉。
- **请求体停滞**：读请求体时 30 秒收不到一个字节，返回 408 并关掉连接。

## 路由 trace

内存里保留最近 1000 条，`GET /api/v1/routes?limit=` 读取，每条同时推 SSE `route` 事件。

每条 trace 包含：请求的模型和解析后的规范名、策略、是否命中亲和、每次尝试（key、是否在冷却、排队时长、状态、分类、耗时）、最终状态、首字耗时，以及转换时的降级说明（推理状态带不回去、关掉了推理、去掉了别家的推理块）。

## 测试

**`internal/daemon/routing`**：

- 分类表；
- 限流和 5xx 的退避，以及"安静 30 分钟后重新计数"；
- 冷却状态的落盘和重新加载，文件损坏时当作空；
- 排队上限；
- 会话标识；
- 冷却中的候选排到最后，亲和的 key 在冷却时不提前；
- smart 策略；
- trace 的环形缓冲。

**`internal/daemon/gateway/routing_test.go`**：假厂商按 key 决定行为，覆盖：

- 429 换 key 和 `Retry-After`；
- 5xx 只在换 key 成功时记冷却；
- 阶梯（可控的时钟）；
- 400 不换 key；
- 出内容之前断流、第一个事件就是错误时换 key（原样转发和转换两条路径）；
- 出内容之后断流时发错误事件；
- 首字节超时；
- 心跳；
- `rotate` 和亲和；
- 并发排队超时，`smart` 选空闲的 key；
- 请求体停滞。

**`internal/daemon/server/inference_test.go`**：真实的 Daemon，覆盖：

- SSE `route` 事件；
- `/routes`、`/rests`、`/concurrency`；
- 重启后冷却还在；
- `DELETE /rests`。

人工破坏过三处，每一处都有测试报错：

- 冷却中的候选不排到最后；
- 所有 key 都失败时也补记推迟的冷却；
- 原样转发的流不先攒着。
