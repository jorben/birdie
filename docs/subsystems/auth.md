# 子系统：认证（管理 header 与 API Key）

> 代码：`internal/daemon/auth`。依据：[architecture.md](../architecture.md) §4.3、[M1 计划](../m1/01-plan.md) §5。

## 管理 header（`admin-headers`）

文本文件，0600，第一行是格式标识，之后每行一组，制表符分隔：

```
# birdie admin headers v1
# Written by birdied; do not edit while it runs. Values are SHA-256 hashes.
# id	name	header	sha256	createdAt
ah_7k3q9v2mxw4p	laptop	X-Birdie-Admin-Key	sha256:9f86d0…	2026-12-05T10:00:00Z
```

- **组 id**：`ah_` + 12 位随机（约 60 bit），`add` 时生成，`rotate` 不变。删掉的 id 没有单独记录，靠随机性保证不复用。
- **组名**：1–64 个字符，可以有中文和空格，不能有控制字符和 `/`，不区分大小写唯一，`env` 保留。
- **值**：32 字节随机数的 base64url（43 个字符），只存 SHA-256；校验时 header 名不区分大小写，哈希做常量时间比较，遍历所有组。
- **`env` 组**：`--admin-header` / `BIRDIE_ADMIN_HEADER` 给的一组，组名和组 id 都是 `env`，只在内存里，不能经 API 或子命令轮换、删除。值至少 16 个可打印 ASCII 字符。

## API Key（`keys.json`）

```json
{"version":1,"keys":[{"id":"key_…","owner":"ah_…","name":"claude-code","prefix":"bk-c0IBQ","hash":"sha256:…","models":["…"],"createdAt":"…"}]}
```

- 明文是 `bk-` + 43 个 base64url 字符；`prefix` 是明文前 8 位，只用于界面和日志。
- `owner` 是签发请求所用那组管理 header 的组 id，由 Daemon 从认证信息里取，不接受客户端自报。
- 签发只签发；`RevokeByName(owner, name, keep)` 吊销同一 owner 下同名的其他 key，幂等。
- `models` 为空表示全部模型；推理面在 W5 起按解析后的规范名检查。
- **最近一次使用**（M2 §5.8）：每次 `Verify` 通过时在内存里记下这个 key 的时间，`GET /keys` 的每一项带 `lastUsedAt`（这次启动以来没用过时省略）。不写进 `keys.json`：否则每个推理请求都要写一次文件。重启后为空。桌面端用它确认 Agent 的接入真的生效了。

## 删除管理 header 时连带吊销

`Auth.RemoveHeader(name, revokeKeys, self)`：`revokeKeys` 时先吊销 `owner` 是这一组的所有 key，再删组；中途失败时重试即可。不能删除当前请求自己用的那一组（`self`，经控制 socket 时为空），也不能删 `env` 组。

## 失败策略

两个文件读不出（连 Mirror 的 `.bak` 也不行）时加载失败，Daemon 拒绝启动。不会把读不出的文件当作“没有凭证”，那会让管理面对所有人 401 而推理面的旧 key 悄悄消失，下一次写入还会把它们彻底清掉。

## 日志

只记组名、组 id、key 名和 prefix，绝不记 header 的值和 key 明文（D16）。
