# 子系统：用量账本

> 代码：`internal/daemon/usage`，管理 API 在 `internal/daemon/api/usage.go`。依据：[M1 计划](../m1/01-plan.md) §4.4、W9。

## 账本文件

- 位置：`<data-dir>/usage/YYYY-MM.jsonl`，按记录时间所在的 **UTC** 月份分文件，0600。
- 格式：每次向上游发出的尝试写一行（`pkg/api.UsageRecord`），同一请求的多次尝试共用 `routeId`（W6 起才会有多次）。
- **token 字段的含义**：
  - `in` 是全部输入 token，包含缓存读写的部分，`cacheRead`、`cacheWrite` 是它的子集；
  - `out` 包含推理 token，`reasoning` 是它的子集。
  - 四种协议的写法不同，写入前统一换算：Anthropic 的 `input_tokens` 不含缓存，要加回去；Gemini 的 `candidatesTokenCount` 不含推理，也要加回去。
- **`cost`**：
  - 写入时按目录价格 × provider 的 `priceRate` 算好存下，之后改价格不影响历史；
  - 价格未知时没有这个字段，汇总时计为“未计价”；
  - 缓存读写的价格缺失时按输入价计。
- **`probe`**：测试连接的请求（`POST /providers/{id}/test`），不计费，也不计入汇总。
- **写入**：只追加，每行一次 `write`，行与行不会交错。不逐条 fsync，退出时 fsync。写失败只记日志，不让请求失败。
- **启动时**：截掉每个文件末尾不完整的行（写到一半时断电留下的）。

## 汇总（`GET /api/v1/usage/summary?from=&to=&by=&tz=`）

- 内存里按 “15 分钟（UTC）× 模型 × provider × 调用方 key” 聚合。启动后在后台读一遍账本建立聚合，之后每写一条就增量更新。汇总只读这份聚合，不扫文件。聚合建好之前返回 `503 usage_indexing`，带 `Retry-After: 2`。
- 建立聚合时先清空，再读当时各文件的长度以内的内容；之后的记录由写入路径直接加进聚合，所以不会重复计数。
- `by`：`day`、`model`、`provider`、`key` 的任意组合，默认 `day`。`model` 是发给上游的模型 id。
- `tz`：IANA 时区名，或者 `±HH:MM` 的偏移（M2：本机找不到 IANA 名字的客户端用，如 Windows 上的桌面端；固定偏移不跟着夏令时变），默认 UTC，决定 `day` 的划分。只从这个参数取，不看进程的本地时区。桶取 15 分钟，所以偏移半小时、45 分钟的时区也对得上。
- `from` / `to`：RFC 3339，或按 `tz` 解释的 `YYYY-MM-DD`（`to` 是日期时包含那一整天）。默认是最近 30 天，精度是 15 分钟的桶。
- **每行的字段**：
  - `requests`：请求数；
  - `errors`：状态码 ≥ 400 或带错误的请求数；
  - 各类 token；
  - `cost`；
  - `unpriced`：价格未知、有 token 的成功请求数。
  - 按 `key` 汇总时还带 `keyName`，取最近一条记录里的名字。

## 明细（`GET /api/v1/usage/records?from=&to=&cursor=&limit=`）

读文件，新的在前。`limit` 取 1–1000，默认 100。游标是 `YYYY-MM:N`，表示从那个文件的第 N 行之前接着往前读，可以跨月份文件。

## 保留期

`PUT /settings` 的 `usageRetentionMonths`（[settings.md](settings.md)）：保留最近 N 个月（含当月，按 UTC 月份），0 表示一直保留（默认）。聚合建好之后清理一次，之后每 6 小时一次，按整月删账本文件，同时去掉聚合里更早的桶。

## SSE

每写一条记录，推一个 `usage` 事件，`data` 是这条记录。

## 还没做

- **按 `account` 汇总**：插件账号的记录已经带 `account`（显示名），汇总的 `by` 还不支持它，桌面端需要时再加。

## 测试

`internal/daemon/usage/usage_test.go`：

- Index 前后的记录不重复计数；
- 探测请求不计入；
- 未计价和失败的统计；
- 按 `Asia/Shanghai`、`Asia/Kolkata`（+05:30）、`Asia/Kathmandu`（+05:45）、UTC 划分自然日；进程本地时区设成 +05:45 也不影响；
- 删掉账本文件后汇总不变（证明不扫文件），重启后从文件重建；
- 截掉写到一半的行；
- 跨月份的游标分页。

`internal/daemon/server/inference_test.go` 用真实的 Daemon 走一遍：

- 四种协议的流式请求经 Chat 上游，token 不为 0，花费按兜底目录的价格 × `priceRate`；
- SSE `usage` 事件；
- 汇总和明细接口；
- 探测请求的记录；
- 重启后汇总从账本重建。
