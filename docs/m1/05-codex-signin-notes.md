# Codex 登录核实结果

> 日期：2026-12-06。按 [04-codex-signin-checklist.md](04-codex-signin-checklist.md) 实测，账号是一个 ChatGPT Plus 个人账号。工具是仓库外的一次性脚本（Python 标准库），token 只存在本机临时目录的 0600 文件里，屏幕和本文只出现长度、有效期、字段名和账号标识的哈希前缀。
> 结论：magpie 快照里的参数**全部仍然有效**；有三处和预想不同（`earliest_refresh_at`、回调地址多了 `iss`、旧 refresh token 没有立即作废），对插件宿主的设计有影响，见 §3。

## 1. 结果表

| 项 | 结果 |
| --- | --- |
| client id `app_EMoamEEZ73f0CkXaXp7hrann` 仍然被接受 | 是 |
| scope 仍然被接受 | 是，返回的 `scope` 与请求的完全一致：`openid profile email offline_access api.connectors.read api.connectors.invoke` |
| 回调地址仍然是 `localhost:1455`，地址栏里带 `code` 和 `state` | 是。参数是 `code`、`iss`、`scope`、`state`，**多了 `iss`**（RFC 9207 的授权服务器标识） |
| 授权码多久内可以换 token | 授权页打开 219 秒后换成功；准确的过期时间没有测 |
| 换 token 返回的字段 | `access_token`、`token_type`（`Bearer`）、`expires_in`、`scope`、`id_token`、`refresh_token`，以及**新字段 `earliest_refresh_at`**（Unix 秒） |
| `access_token` 有效期 | `expires_in` 864000 秒，即 **10 天**；JWT 的 `exp - iat` 相同 |
| `earliest_refresh_at` | 签发后第 9 天，即过期前 1 天。在它之前刷新**也成功**，所以只是建议时间，不是硬限制 |
| 每次刷新 refresh token 是否轮换 | **是**，每次都换新的（长度也会变，196 → 211 字符） |
| 刷新时 access token、`id_token` | 都换新的；新 `id_token` 的 `sub` 不变 |
| 旧 refresh token 再用 | **成功**，被替换 15 分钟后也成功，不报 `refresh_token_reused`；其他分支上较新的 token 也没有被连带作废。见 §2 |
| `id_token` 里的账号标识 | `sub`；`https://api.openai.com/auth` 下有 `chatgpt_account_id`、`chatgpt_user_id`、`user_id`（本账号里后两者相同）、`chatgpt_plan_type`（`plus`）、`organizations`（1 个）、订阅起止时间、`groups` 等。`chatgpt_account_id` 和 `chatgpt_user_id` 不同 |
| 同一邮箱的 Team 席位是否有不同的 `chatgpt_account_id` | **没有验证**（手头只有 Plus 账号） |
| 设备码当前是否可用 | **可用**：`deviceauth/usercode` 返回 200，有 `device_auth_id`、10 位 `user_code` |
| 设备码的 `interval`、有效期 | `interval` 是字符串 `"5"`（秒）；`expires_at` 是签发后 15 分钟。没有走完设备码登录 |

## 2. 旧 refresh token 的宽限期

R1 被替换后，分别隔约 2、5、10、15 分钟再用它刷新，**四次都是 200**，每次都签出一组新的 token。随后（替换后约 17 分钟）再分别用三个分支上的 refresh token 刷新：R2 的下一代（R3）、R1 第 15 分钟重用时签出的那一个、以及已经用过一次的 R2 本身，**也全部成功**。

结论：至少在 17 分钟内，用过的 refresh token 不会作废，重用也不会让整条链失效，和 magpie 注释里记录的 `refresh_token_reused` 不一样。可能的原因：宽限期比 17 分钟长、只在某些条件下（例如更长时间后、或换了客户端特征）才检测重用，或者厂商改了策略。没有测更长的间隔。

两面的影响：

- **不能依赖这个宽松**：没有书面保证，厂商随时可能收紧，所以“刷新发出后不随请求取消、新凭证落盘才算完成”照旧（§3 第 2 条）。
- **旧 refresh token 泄露后仍然可用**：轮换并没有让旧 token 失效，备份、同步盘里留下的旧 `accounts.json` 里的 token 照样能用。这正是凭证要加密存储的原因之一（计划 §4.4）；“删除账号”时 Daemon 只能删掉本地凭证，无法让厂商那边的会话失效，界面上要提示用户去 ChatGPT 的安全设置里退出。

## 3. 对 birdie 设计的影响

1. **刷新时机按 `earliest_refresh_at` 和过期时间来定**，不要每次启动或每次请求都刷新：access token 有 10 天，厂商建议最后一天再刷新。宿主（计划 §9.2）只在“过了 `earliest_refresh_at`”或“上游返回 401”时调用插件的 `Refresh`。`earliest_refresh_at` 是 Codex 特有的字段，由插件解释；宿主需要的是插件告诉它“下次什么时候该刷新”，W10 定 `Credential` 时考虑加一个通用的 `RefreshAfter time.Time`。
2. **刷新一旦发出仍然不能随请求取消**（计划 §9.2 已写）：refresh token 每次轮换。实测旧 token 17 分钟内仍然可用（§2），但这没有保证，magpie 见过 `refresh_token_reused`，所以“新凭证落盘之后才算刷新完成”这条不变。
3. **回调地址的解析要接受 `iss`**：`pkg/plugin` 的回调地址解析辅助函数（计划 §9.1）除了取 `code`、校验 `state`，遇到 `iss` 时校验它等于授权服务器（`https://auth.openai.com`），不等就拒绝。这是 RFC 9207 防混淆攻击的做法，参数缺失时不报错。
4. **`Credential.Subject` 用 `chatgpt_account_id` 加 `chatgpt_user_id`**，例如 `<chatgpt_account_id>/<chatgpt_user_id>`。只用 `chatgpt_user_id`，同一个人在两个 Team 工作区的席位会被当成一个账号（magpie 吃过这个亏）；只用 `chatgpt_account_id`，同一个 Team 工作区里的不同成员会被当成一个。Team 账号的实际情况没有验证，W12 有条件时补测。
5. **设备码目前可用**，Codex 原型可以同时实现 `paste` 和 `device`；`interval` 是字符串，解析时按字符串处理（magpie 也是这样）。
