# 子系统：插件接口与插件宿主

> 代码：`pkg/plugin`（接口，独立 module，只依赖标准库）、`pkg/plugin/decl`（界面声明）、`pkg/plugin/plugintest`（插件作者用的测试骨架）、`internal/daemon/account`（宿主）、`test/fakeplugin`（测试专用插件和 `main`）。依据：[architecture.md](../architecture.md) §2.4–§2.6、§5，[M1 计划](../m1/01-plan.md) §9.1、§9.2。

## `pkg/plugin` v0

当前版本 `pkg/plugin/v0.1.0`（2026-12-06）。v0 阶段不承诺兼容；接口改了要先打新 tag，再改主 module 的 `go.mod`（[M1 计划](../m1/01-plan.md) §9.4）。

按 architecture.md §2.4 的草案实现，下面只记和草案不同或草案没写的地方。

- **`Info` 就是 `decl.Info`**（类型别名）。名称、说明、图标、主页、授权方式、设置项 schema 和协议都是纯数据，`pkg/api` 直接引用，桌面端不需要 import `pkg/plugin`。
- **协议**：`Info.Protocol` 是 `chat` / `responses` / `anthropic` / `gemini` 之一。网关把客户端请求转换成这种协议，放进 `Request.Body`；`Do` 返回的回复也按它解析。所以插件账号和普通 provider 共用 §7 的协议转换。
- **`Request`**：`Model`（`<plugin-id>/<model>` 里的 `<model>`）、`Stream`、`Body`、`Header`。`Header` 只带插件可能用到的几个客户端请求头：`anthropic-beta`、`anthropic-version`、`User-Agent` 和会话头，不带客户端的 API Key。
- **`AuthStart`**：`AuthID` 是插件自己用来找回这次授权的 id（PKCE verifier、state、设备码），宿主对外另发一个 `au_…` 的 id。`ExpiresAt` 为零值时按 15 分钟算。
- **统一错误**：
  - `ErrUnauthorized`：access token 失效；
  - `*plugin.Error`，`Code` 是 `decl.Err*` 之一：`needs_reauth`、`quota_exhausted`（带 `RetryAfter`）、`refused`、`device_unavailable`、`state_mismatch`、`auth_expired`、`invalid_input`；
  - 构造函数：`NeedsReauth`、`QuotaExhausted`、`Refused`、`DeviceUnavailable`、`AuthExpired`；
  - `CodeOf(err)` 取出错误码。
- **OAuth 辅助**：
  - `ParseCallback(input, wantState, wantIssuer)` 解析用户粘贴的内容，接受：整个回调地址（查询串或 `#` 后面）、只有查询串、纯授权码、`code#state`。校验规则：
    - 地址形式必须带对的 `state`；
    - 带 `iss` 时必须等于 `wantIssuer`，末尾的 `/` 不计；
    - 带 `error` 时返回 `refused`。
  - `NewPKCE()`、`RandomToken(n)`。
- **`Register` 绑定模块（D24）**：`Register(id, f)` 用 `runtime.Caller` 记下调用者所在的包，`Registrations()` 交给宿主。id 不合法（规则同 provider id，不能是 `group`、`auto`）或 factory 为 nil 时不 panic，把错误记在注册里，宿主启动时报出来。

## 宿主

### 绑定和确认

- **启动时绑定**：按 BuildInfo 里的模块，用最长前缀把注册者的包对应到模块。以下情况拒绝启动，并列出相关模块：
  - 找不到对应的模块；
  - id 不合法；
  - 同一个 id 被两个模块注册；
  - 同一模块重复注册。
- **确认（D26）**：`plugins.json` 记 `confirmed: {id: {module, version, by, at}}` 和 `disabled: [id…]`。
  - **已确认**：`confirmed[id].module` 等于正在运行的模块。版本变了照常服务，记下 `previousVersion`，启动日志打印“版本变化”，并把新版本写回文件。
  - **`BIRDIE_TRUSTED_PLUGINS`**：`module@version` 或 `module@*`，只在内存里生效，`confirmedBy` 是 `env`。
  - **换了模块**（同一个 id 来自 fork）：变回未确认。
- **确认的三种入口**：`PUT /api/v1/plugins/{id}`（记为 `desktop`）、`birdied plugins confirm <module>@<version>`（经控制 socket，记为 `cli`）、环境变量。请求里的模块和版本必须和正在运行的一致，否则返回 `409 confirm_mismatch`。
- **未确认的插件不调用 `Factory`**，所以没有 `Decl`；确认后立即调用。`Factory` 或 `Info()` 出错、panic，或 `Info` 不合法（协议不认识、授权方式的类型不认识、图标超过 32 KB）时，插件状态是 `error`。
- **插件状态**按下面的顺序判断：`conflict`（id 和已有 provider 相同，provider 照常服务）→ `unconfirmed` → `error` → `disabled` → `ready`。冲突在每次读取时现算，provider 改名后插件自动恢复；新建 provider 或改名成插件 id 时返回 `id_conflict`。
- **启动日志**：逐个列出模块、版本、校验和、状态和确认方式；未确认的提示确认命令。

### 授权（D35）

- `POST /accounts/authorize {plugin, method, account?}`：
  - 插件给的地址不是带主机名的 `https://` 时，返回 `502 plugin_error`，不交给客户端，日志里只记 scheme；
  - 设备码方式必须有 `userCode`。
- **paste**：
  - `POST /accounts/authorize/{authId}/paste {input}` 把原文交给 `Finish`。`Finish` 在独立的 context 里运行（最多 1 分钟），不随请求取消：授权码交给厂商后中途放弃，就拿不到 token 了。
  - 粘贴的内容不对（`state_mismatch`、`invalid_input`）时这次授权保留，可以重新粘贴；其他结果都结束这次授权。
- **device**：Daemon 在后台调用 `Finish(ctx, authID, "")` 直到完成或过期，结果经 SSE `account.changed`（带 `authId`）推送。`DELETE /accounts/authorize/{authId}` 取消。
- **账号标识**：按（插件 id，`Subject`）识别，`Subject` 为空按失败处理。
  - 相同 `Subject`：更新凭证，设置和 id 保留；
  - 带 `account` 而 `Subject` 对不上：返回 `409 account_mismatch`，什么都不改；
  - 不带 `account` 而 `Subject` 已存在：也是更新，不新建。
- **授权完成后**：在后台拉一次模型列表。

### 账号和凭证

- **`accounts.json`**（0600）：凭证（插件的 `Data`）和密文设置都以 `enc:v1:` 存储。解不开的账号变成 `needs-reauth`，原密文保留，Daemon 照常启动。
- **账号状态**：
  - `ready`；
  - `needs-reauth`：刷新被拒绝，或 `Do` 返回 `needs_reauth`。不再是候选；
  - `error`：插件最近一次调用出错或 panic。**仍然是候选**，下次成功时自动恢复为 `ready`。一次 panic 不应该让账号永久停用。
- **设置**：`PUT /accounts/{id}/settings {settings, revision}`，按插件声明的 schema 校验类型、枚举和范围。
  - 整体替换，但密文字段不出现时保留原值，写 `null` 时清除；
  - 响应里没有密文字段的值，只有 `secretsSet`；
  - `Host.Settings(account)` 返回解密后的值并补上默认值，而且只返回这个插件自己的账号。

### 刷新（single-flight）

- **触发**：只在过了 `RefreshAfter`，或 `Do` 得到 `ErrUnauthorized` / 401 时刷新。后台每 10 分钟检查一次过期的账号，避免 refresh token 闲置过期。
- **串行**：同一账号同一时间只有一次刷新，其他请求等它的结果。调用方带着它看到的凭证代数，凭证已经被别的请求刷新过时直接用新的。
- **不随请求取消**：刷新在独立的 context 里进行（最多 30 秒）。触发它的请求取消时，那个请求立即返回，刷新照样完成。
- **先写盘再用**：新凭证写盘之后才给后续请求用。写盘失败时仍在内存里使用新凭证（旧的 refresh token 可能已经作废），日志报错。
- **401 重试**：`Do` 得到 `ErrUnauthorized` 或 401 回复时刷新一次再重试。这时还没向客户端写出任何东西。

### 进入路由

`Manager.Providers()` 把每个 `ready` 的插件表示成一个 provider：

- 每个账号是一个 key（`needs-reauth` 的不可用）；
- 模型是各账号模型的并集；
- 端点只有插件声明的那种协议，地址是 `plugin://<id>`，不会被访问。

gateway 在解析模型名时把它们和普通 provider 放在一起，provider 优先。所以插件账号享有 W6 的候选、回退、冷却、亲和和并发控制，发请求时改调 `Manager.Do`。

`Do` 把插件的结果转成普通的上游回复，gateway 按普通的上游失败处理：

| 插件的结果 | 转成 |
| --- | --- |
| `needs_reauth` | 401（账号同时变成 `needs-reauth`） |
| `quota_exhausted` | 429，带 `Retry-After` |
| `refused` | 403 |
| panic | 502 |
| 其他错误 | 当作连不上上游 |

错误体按插件协议的形状写。

模型名的前缀是插件 id，而插件不能服务时：

| 插件状态 | 返回 |
| --- | --- |
| 未确认 | `403 plugin_unconfirmed`（Chat / Responses 的错误体里 `code` 就是它） |
| 关掉 | `404` |
| 加载失败 | `503` |
| 没有 ready 的账号 | `503`，说明要先授权 |

其他约定：

- **用量**：插件账号的记录带 `account`（显示名），不计价：订阅不按 token 付费。
- **`/models`**：管理面和推理面的模型列表都包含插件的模型，`kind` 是 `plugin`，不带价格。
- **`count_tokens` / `countTokens`**：对插件不转发，用估算。

### 隔离

调用插件的每个入口都 `recover`，包括 `Factory`、`Info`、`Authorize`、`Finish`、`Refresh`、`Models`、`Do`，以及读和关闭插件给的回复体。panic 时记日志（带堆栈）、把账号标为 `error`、返回 `plugin_error`；Daemon 和其他请求不受影响。

### Host 能力

| 能力 | 做法 |
| --- | --- |
| `DataDir()` | `<data-dir>/plugins/<id>/`，调用 `Factory` 前创建 |
| `Logger()` | 带 `plugin=<id>`，过滤凭证：属性名含 token、secret、password、authorization、cookie、credential、apikey、verifier、code 的值一律打码；字符串里的 `Bearer …`、JWT、`sk-` / `rt-` / `at-` / `bk-` 前缀的值也打码 |
| `HTTPClient()` | `outbound.Client("")`，遵循代理环境变量，含 `ALL_PROXY` |
| `Progress()` | 推 SSE `plugin.progress` |

## 管理 API 和运维子命令

| 方法和路径 | 说明 |
| --- | --- |
| `GET /plugins`、`GET /plugins/{id}` | 插件：模块、版本、校验和、状态、确认方式、账号数、`decl`（确认后才有） |
| `PUT /plugins/{id}` | `{confirm?: {module, version}, enabled?}` |
| `GET /accounts`、`GET /accounts/{id}` | 账号，不含凭证 |
| `POST /accounts/authorize` | 发起授权 |
| `POST /accounts/authorize/{authId}/paste` | 提交粘贴的内容。新建账号返回 201，更新已有账号返回 200 |
| `DELETE /accounts/authorize/{authId}` | 取消授权 |
| `PUT /accounts/{id}/settings` | 账号设置 |
| `DELETE /accounts/{id}` | 删除账号 |

- **控制 socket**：只开放 `GET /plugins` 和 `PUT /plugins/{id}`。
- **运维子命令**：
  - `birdied plugins list [--json]`；
  - `birdied plugins confirm <module>@<version> [--json]`：确认这个模块注册的所有插件 id。帮助文字里写明插件的权限和“只确认你信任的插件”。
- **`GET /info`**：`plugins` 由宿主列出，只包含注册了插件的模块。
- **`capabilities`**：加上 `plugins`、`accounts`。

## 测试

- **`pkg/plugin`**：
  - 从函数名取包路径，包括转义的 `.`；
  - `Register` 的错误；
  - `ParseCallback` 的 16 种输入；
  - 错误码；
  - PKCE。
- **`test/fakeplugin`**：用 `plugintest.Flow` 跑浏览器授权和设备码两条“授权 → 列模型 → 流式请求”，再测 refresh token 轮换后旧 token 作废。
- **`internal/daemon/account`**：可编程的测试插件，覆盖：
  - 绑定（两个模块同 id、包不在任何模块、最长前缀）；
  - 确认的各种情况（未确认不调用 `Factory`、版本不符、换版本、关掉、环境变量的精确版本和 `*`、fork）；
  - paste 授权和重新授权，包括 `account_mismatch`、同一 `Subject` 更新、空 `Subject`；
  - device 授权和取消；
  - 5 种不安全的授权地址；
  - 刷新：触发它的请求取消后照样完成并落盘，5 个并发请求只刷新一次；
  - 401 后刷新重试，刷新被拒绝后变成 `needs-reauth`；
  - 额度错误转成 429；
  - panic 隔离（`Do`、回复体、`Factory`）；
  - 设置；
  - 给 gateway 的表示和 id 冲突；
  - 解不开的凭证；
  - 日志打码。
- **`test/e2e`**：编译 `test/fakeplugin/cmd/birdied-fake`，它和 `birdie-build` 生成的 `main` 一样，用真实进程走一遍：
  - 未确认时不调用 `Factory`、请求返回 `plugin_unconfirmed`；
  - provider 不能占用插件 id；
  - 用纯净版的 `birdied plugins confirm` 确认（版本不符时被拒）；
  - paste 授权，`accounts.json` 里没有 token 原文；
  - Chat 原样转发和 Anthropic → Chat 转换都经插件回答；
  - `/models` 和用量记录；
  - panic 隔离；
  - `account_mismatch` 和 `state_mismatch`，然后成功重新授权；
  - 设备码授权经 SSE 推送结果；
  - 另一个用例覆盖：`BIRDIE_TRUSTED_PLUGINS` 确认、管理 API 确认（模块不符时被拒）、`http://` 授权地址被拒、关掉后返回 404。

人工破坏过五处，每一处都有测试报错：

- 未确认也调用 `Factory`；
- 刷新随请求取消；
- 去掉 https 检查；
- 去掉 `account_mismatch` 检查；
- 去掉 `recover`。

## 还没做的

- `Quoter`（额度）的管理 API 和展示：接口已定义，宿主还没调用（M3 界面需要时加）。
- 插件账号的设置在 `Do` 之外的用途（例如按设置选区域）由插件自己读 `Host.Settings`，宿主不解释。
- `plugintest` 只有一条用例；完整的一致性测试在 M3。
