# Codex 登录方式核实清单（W12 第一步）

> 计划 §9.5 要求开工前实测 Codex 的 OAuth 参数，结果作为 Codex 插件原型（W12）和 M3 正式插件的输入。这一步要用真实的 ChatGPT 账号，只能由所有者本人操作。下面的参数取自 magpie 快照 `6dbd6e5` 的源码（`internal/provider/signin.go`、`account.go`、`codex_device_signin.go`、`codex_request.go`），核实的就是它们现在是否仍然有效。
> 全程不需要 birdie 的代码，只用 `openssl`、`curl`、`jq`。

## 0. 安全须知

- 尽量用一个测试用的 ChatGPT 账号。
- 下面会拿到 `access_token`、`refresh_token`、`id_token`，它们等同于账号密码：只放在临时目录的变量里，**不要**写进本仓库、笔记、聊天记录或 issue。结果表里只记“是 / 否 / 数值”，不记 token 本身。
- 做完后在 ChatGPT 的“设置 → 安全”里退出这个会话（或等它过期）。

## 1. 已知参数（magpie 快照）

| 项 | 值 | 来源 |
| --- | --- | --- |
| 授权地址 | `https://auth.openai.com/oauth/authorize` | `signin.go` `codexAuthorizeURL` |
| token 地址 | `https://auth.openai.com/oauth/token` | `account.go` `codexTokenURL` |
| client id | `app_EMoamEEZ73f0CkXaXp7hrann`（Codex CLI 自己的 OAuth client） | `account.go` `codexClientID` |
| scope | `openid profile email offline_access api.connectors.read api.connectors.invoke` | `signin.go` `codexScopes` |
| 回调地址 | `http://localhost:1455/auth/callback`（只允许这个端口） | `signin.go` |
| 授权地址的额外参数 | `id_token_add_organizations=true`、`codex_cli_simplified_flow=true`、`originator=codex_cli_rs`，PKCE `S256` | `signin.go` |
| 换 token | `application/x-www-form-urlencoded`：`grant_type=authorization_code`、`code`、`redirect_uri`、`client_id`、`code_verifier` | `signin.go` `codexExchange` |
| 刷新 | `application/json`：`client_id`、`grant_type=refresh_token`、`refresh_token`、`refresh_reason` | `account.go` `codexRefresh` |
| 请求头 | `originator: codex_cli_rs`，`User-Agent` 仿 Codex CLI | `codex_request.go` `codexClientHeaders` |
| 设备码 | `POST https://auth.openai.com/api/accounts/deviceauth/usercode`，JSON `{client_id}`；用户在 `https://auth.openai.com/codex/device` 输入；轮询 `POST /api/accounts/deviceauth/token`，JSON `{device_auth_id, user_code}`，`403`/`404` 表示还没输入；成功时返回 `authorization_code` 和 `code_verifier`，再用回调地址 `https://auth.openai.com/deviceauth/callback` 换 token；用户码 15 分钟有效 | `codex_device_signin.go` |
| 已知的风险 | 刷新时 refresh token 会轮换；一次刷新的回复丢了，手里的旧 token 再刷新会得到 `refresh_token_reused`，账号就掉线了。magpie 因此在刷新发出后**不随请求取消**（`context.WithoutCancel`，30 秒上限） | `account.go` 注释 |

## 2. 浏览器登录（对应 `paste`）

```sh
cd "$(mktemp -d)"
CLIENT_ID=app_EMoamEEZ73f0CkXaXp7hrann
REDIRECT=http://localhost:1455/auth/callback
VERIFIER=$(openssl rand -base64 48 | tr '+/' '-_' | tr -d '=\n')
CHALLENGE=$(printf %s "$VERIFIER" | openssl dgst -sha256 -binary | openssl base64 | tr '+/' '-_' | tr -d '=\n')
STATE=$(openssl rand -hex 16)
URL="https://auth.openai.com/oauth/authorize?response_type=code&client_id=$CLIENT_ID&redirect_uri=$(jq -rn --arg v "$REDIRECT" '$v|@uri')&scope=$(jq -rn --arg v 'openid profile email offline_access api.connectors.read api.connectors.invoke' '$v|@uri')&code_challenge=$CHALLENGE&code_challenge_method=S256&id_token_add_organizations=true&codex_cli_simplified_flow=true&state=$STATE&originator=codex_cli_rs"
open "$URL"     # Linux 用 xdg-open
```

登录后浏览器会跳到 `localhost:1455`，显示“无法访问此网站”，这是预期的。把地址栏里的整个地址复制下来：

```sh
PASTED='把地址栏的内容粘贴到这里'
CODE=$(printf %s "$PASTED" | sed -n 's/.*[?&]code=\([^&]*\).*/\1/p')
GOT_STATE=$(printf %s "$PASTED" | sed -n 's/.*[?&]state=\([^&]*\).*/\1/p')
[ "$GOT_STATE" = "$STATE" ] && echo "state 一致" || echo "state 不一致"

curl -sS https://auth.openai.com/oauth/token \
  -H 'originator: codex_cli_rs' \
  -d grant_type=authorization_code --data-urlencode "code=$CODE" \
  --data-urlencode "redirect_uri=$REDIRECT" -d client_id=$CLIENT_ID \
  --data-urlencode "code_verifier=$VERIFIER" > tok.json
jq 'with_entries(if (.key|test("token")) then .value = "(\(.value|length) 字符)" else . end)' tok.json
```

最后一条只显示各字段的长度和 `expires_in` 等非机密字段。再看 `id_token` 里有哪些稳定的账号标识（用来定 `Credential.Subject`，architecture.md §2.4）：

```sh
jq -r .id_token tok.json | cut -d. -f2 | tr '_-' '/+' | base64 -d 2>/dev/null | jq '{sub, email, "auth": ."https://api.openai.com/auth" | {chatgpt_account_id, chatgpt_plan_type, chatgpt_user_id}}'
```

## 3. 刷新与轮换

```sh
R1=$(jq -r .refresh_token tok.json)
curl -sS https://auth.openai.com/oauth/token -H 'Content-Type: application/json' -H 'originator: codex_cli_rs' \
  -d "$(jq -n --arg c $CLIENT_ID --arg r "$R1" '{client_id:$c, grant_type:"refresh_token", refresh_token:$r, refresh_reason:"birdie-check"}')" > tok2.json
R2=$(jq -r .refresh_token tok2.json)
[ "$R1" = "$R2" ] && echo "refresh token 没有轮换" || echo "refresh token 轮换了"
jq '{expires_in, has_access: (.access_token != null), has_id: (.id_token != null)}' tok2.json

# 再用旧的 R1 刷新一次：预期失败，记下错误码（magpie 见到的是 refresh_token_reused）
curl -sS https://auth.openai.com/oauth/token -H 'Content-Type: application/json' -H 'originator: codex_cli_rs' \
  -d "$(jq -n --arg c $CLIENT_ID --arg r "$R1" '{client_id:$c, grant_type:"refresh_token", refresh_token:$r, refresh_reason:"birdie-check"}')" | jq '{error, error_description}'
```

注意：旧 token 被拒之后，有的实现会连新的也一起作废。之后再用 `R2` 刷新一次，确认它是否仍然有效，结果一并记下。

## 4. 设备码（对应 `device`）

```sh
curl -sS -i https://auth.openai.com/api/accounts/deviceauth/usercode \
  -H 'Content-Type: application/json' -H 'originator: codex_cli_rs' \
  -d "{\"client_id\":\"$CLIENT_ID\"}"
```

- 返回 `404`：厂商目前关闭了设备码，记下来即可，不用继续。
- 返回 `200`：记下 `user_code`、`interval`，打开 `https://auth.openai.com/codex/device` 输入用户码，然后按第 1 节的格式轮询 `deviceauth/token`，确认能拿到 `authorization_code` 和 `code_verifier`，并能换到 token。

## 5. 结果表（填写后保存为 `docs/m1/05-codex-signin-notes.md`）

| 项 | 结果 | 日期 |
| --- | --- | --- |
| client id 仍然被接受 | | |
| scope 仍然被接受（有没有 `invalid_scope`） | | |
| 回调地址仍然是 `localhost:1455`，地址栏里带 `code` 和 `state` | | |
| 换 token 返回的字段（`id_token` / `access_token` / `refresh_token` / `expires_in`） | | |
| `access_token` 有效期（`expires_in`，秒） | | |
| 每次刷新 refresh token 是否轮换 | | |
| 旧 refresh token 再用时的错误码；之后新 token 是否仍有效 | | |
| `id_token` 里适合当 `Subject` 的字段（`sub`、`chatgpt_account_id`、`chatgpt_user_id`） | | |
| 同一邮箱的 Team 席位是否有不同的 `chatgpt_account_id` | | |
| 设备码当前是否可用（`200` / `404`） | | |
| 设备码的 `interval`、有效期 | | |
| 其他意外情况 | | |

## 6. 对 birdie 设计的影响（核实后检查）

- **刷新不能随请求取消**：如果确认 refresh token 每次轮换，插件宿主的串行刷新（计划 §9.2）在发出刷新请求后，不能因为触发它的那个 Agent 请求被取消而丢掉回复；要用独立的 context 和上限，新凭证原子落盘后才算完成。这条已经写进宿主的职责，W10 测试要覆盖“触发刷新的请求中途取消”。
- **`Subject` 的取值**：用 `chatgpt_account_id` 还是 `sub`，取决于第 5 节最后两行。magpie 吃过“按显示名匹配，同一邮箱的两个 Team 席位被当成一个”的亏（docs/m1/03-lessons.md §1）。
