# 子系统：实例级设置

> 代码：`internal/daemon/settings`，管理 API 在 `internal/daemon/api/settings.go`。依据：[M1 计划](../m1/01-plan.md) §8.2。

M1 只有两项：

| 字段 | 说明 | 默认 |
| --- | --- | --- |
| `firstByteTimeout` | 流式请求从收到到开始输出的上限（§7.6），Go 的时长写法（`55s`、`2m`），`"0"` 表示不限；最多 10 分钟。改了立即生效，不用重启 | 启动参数 `--first-byte-timeout` / `BIRDIE_FIRST_BYTE_TIMEOUT`（`55s`） |
| `usageRetentionMonths` | 用量账本保留几个月（含当月），0–120，0 表示一直保留（[usage.md](usage.md)） | 0 |

- **存储**：`settings.json`。只记设置过的值，从没设置过的项取默认值；一旦 `PUT` 过，两项都写进文件，之后启动参数不再起作用。文件读不出时先回退到上一份好的（`lastgood`），都不行就拒绝启动（§4.3）。
- **`GET /api/v1/settings`**：现在生效的值和 `revision`。
- **`PUT /api/v1/settings`**：整体替换，必须带读到的 `revision`，否则返回 `409 revision_conflict`；值不合法时返回 `400 invalid_argument`。变化推 SSE `config.changed`（`resource: settings`）；`capabilities` 加上 `settings`。

测试：`internal/daemon/settings`（默认值、校验、`revision`、重新加载后启动参数不再起作用、文件损坏时回退）；`internal/daemon/server/settings_test.go`（真实的 Daemon 上改了 `firstByteTimeout` 后，卡住的上游在新的上限返回 504；重启后保留）。
