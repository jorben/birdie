# 子系统：路由组与自动发现组

> 代码：`internal/daemon/group`（存储和校验）、`internal/daemon/gateway/resolve.go`（展开）、`route.go`（多目标的主循环）、`internal/daemon/api/groups.go`（管理 API）。依据：[M1 计划](../m1/01-plan.md) §7.2、§7.4 G5、§8.2，[magpie 迁移清单](../magpie/10-migration-notes.md) 的路由组一行。

## 路由组（`groups.json`）

| 字段 | 说明 |
| --- | --- |
| `id` | `[a-z0-9-]{1,32}`，客户端写 `group/<id>`。组的 id 和 provider id 不在一个命名空间里：`group` 是保留的 provider id |
| `name`、`note` | 显示名（默认等于 id）；一行备注，最多 500 字节，不发给 Agent 或厂商 |
| `members` | 1–64 个，按顺序。每个是下面三种之一 |
| `routing` | 全部成员的全部 key 之间的策略：`order`（默认）/ `rotate` / `smart`，和 provider 的含义相同 |
| `revision` | 每次修改加一，`PUT` 必须带读到的值 |

成员的三种写法：

- `<provider 或插件 id>/<model>[:<effort>]`：模型不必在列表里（和 §7.2 的“已知前缀透传”一样）。带档位时固定这个成员的推理档位，优先于请求的后缀。
- `auto/<model>`：展开成自动发现组的全部成员。
- `group/<id>`：嵌套另一个组，最多 8 层。组之间的环在保存时拒绝，解析时再兜底一次。

没有迁移的 magpie 功能：规则、分类器、意图、Review、绑定账号/key、按组脱敏、模板、`Match` 模式、`Former`（改名后仍认旧 id）。

### 保存时的检查

- 成员的前缀必须是现有的 provider 或编进来的插件；组成员必须是现有的组；不能成环。
- **provider 被组引用时不能删除**：`DELETE /providers/{id}` 返回 `409 in_use`，错误里列出这些组。
- **provider 改名时组的成员跟着改**：包括带档位后缀的，改过的组 `revision` 加一。
- **组改名**（`PUT` 带新的 `id`）：其他组里的 `group/<旧 id>` 一起改；被别的组引用的组不能删除。
- `groups.json` 读不出时 Daemon 拒绝启动（§4.3）。

## 自动发现组 `auto/<model>`

两个以上启用的 provider（或插件）的模型列表里都有的同一个模型 id，自动成组：

- **不保存**，每次按模型列表现算；只出现在 `GET /groups`（带 `auto: true`，只读）和 `/models` 里。
- **成员**是这些 provider 的 `<provider>/<model>`，按 provider 的顺序；策略是 `order`。
- **裸模型名有两个以上 provider 提供时等同 `auto/<model>`**（§7.2）。只有一个提供时就是它，规范名是 `<provider>/<model>`。
- 显式写 `auto/<model>` 而只有一个 provider 有它时，照样路由过去；一个都没有时返回 404。

## 解析和路由

模型名解析的完整顺序见 [gateway.md](gateway.md)。解析的结果是一组**目标**（provider + 发给上游的模型 id + 推理档位）：

- 普通的 `<provider>/<model>`：一个目标，策略和计数键是 provider 的；
- 组：成员按顺序展开，重复的目标去掉；现在解析不了的成员（provider 停用、模型被手动禁用、插件不在了）跳过，trace 里记一笔。一个成员都解析不了时返回 503，说明每个成员的原因；
- `auto/<model>`：每个提供它的 provider 一个目标。

**候选是所有目标的所有可用 key**，按目标的顺序、再按 key 在 provider 里的顺序排好，交给 W6 的同一条链路（[routing.md](routing.md)）：

- 策略（`order` / `rotate` / `smart`）作用在全体候选上。`rotate` 按组计数（`group/<id>`、`auto/<model>`），和 provider 自己的计数互不影响。
- 亲和记下回答的成员（`<provider>/<model>`）和 key，同一个对话下次粘在同一个成员的同一个 key 上。
- 冷却、并发上限、排队按候选所在的 provider 和 key 计算，和直接请求这个 provider 时共用。
- 换候选时可能换了 provider，所以上游协议可能不同：每个目标的上游请求体在第一次用到它时准备一次，之后复用。
- 某个目标准备不了请求体时跳过它，trace 里记为 `invalid`，接着试下一个目标。例如 `previous_response_id` 只能原样转发到 Responses 上游，组里的 Chat 成员接不了。所有目标都准备不了时，返回最后一个原因。

**API Key 的模型限制**：

1. 允许规范名（`group/<id>`、`auto/<model>`）：全部成员都可以用；
2. 否则只留下 key 允许的成员（`<provider>/<model>`）；
3. 一个都不留时返回 403。

`/v1/models` 只列 key 允许的规范名，所以只允许某个成员的 key 看不到组名，但请求组名时仍会落到它允许的那个成员上。

**用量和 trace**：

- 用量记录的 `requested` 是客户端写的名字（`group/daily`），`provider`、`model` 是实际回答的成员；
- trace 的 `model` 是规范名，每次尝试带 `model`（这次的成员），`upstreamProtocol` 是最后一次尝试的上游协议。

## `/models`

- 路由组是 `kind: group`、`id: group/<id>`；自动发现组是 `kind: auto`、`id: auto/<model>`。
- 元数据（上下文、推理、工具调用、模态）取自第一个能解析的成员，**不带价格**：成员之间可能不同，花费按实际回答的成员计算。

## 管理 API

| 方法和路径 | 说明 |
| --- | --- |
| `GET /groups` | 保存的组（带 `missing`：现在解析不了的成员），加上自动发现组（`auto: true`） |
| `POST /groups` | 新建，返回 201 |
| `GET /groups/{id}`、`PUT /groups/{id}` | 读取、修改；`PUT` 带 `revision`，带不同的 `id` 时改名 |
| `DELETE /groups/{id}` | 被别的组引用时返回 `409 in_use` |

变化推 SSE `config.changed`（`resource: groups`）；`capabilities` 加上 `groups`。

## 测试

- **`internal/daemon/group`**：
  - 校验：10 种不合法的写法；
  - 档位后缀的拆分（`ollama/qwen3:8b` 不拆）；
  - 嵌套：环、自引用、被引用时不能删除、改名时引用跟着改、重新加载；
  - provider 被引用时不能删除，provider 改名时成员跟着改（别的 id 的前缀不误伤）；
  - 文件损坏时拒绝启动。
- **`internal/daemon/gateway/groups_test.go`**：
  - `rotate` 轮到所有成员的所有 key，各成员收到自己的模型 id；
  - 第一个成员的 key 都失败时换到下一个成员，5xx 在换了成员成功后才记冷却；
  - Anthropic 客户端经组轮到 Responses 上游和 Chat 上游，各自转换；
  - 同一会话粘在同一个成员上；
  - 嵌套组，成员的固定档位优先于请求后缀；
  - 裸名和 `auto/<model>`：第一个 provider 失败时换到第二个；
  - key 的模型限制的三种情况；
  - 接不了请求的成员被跳过。
- **`internal/daemon/server/groups_test.go`**：真实的 Daemon，覆盖：
  - 管理 API 建组，`GET /groups` 带自动发现组，`/models` 的 `kind`；
  - 经推理端口按组和裸名路由；
  - provider 被引用时 `409`，provider 改名时成员跟着改；
  - 旧 `revision` 冲突；
  - 重启后组还在；
  - 删掉组之后 provider 可以删除。

人工破坏过五处，每一处都有测试报错：

- 只用第一个成员；
- 裸名多个 provider 时只取第一个；
- 不按 key 过滤成员；
- 去掉环检测（存储层测试报错，解析时的兜底让网关照常工作）；
- 不接上“provider 被引用时不能删除”。
