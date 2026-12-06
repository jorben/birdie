# 子系统：Provider、预设与模型目录

> 代码：`internal/daemon/provider`、`internal/daemon/catalog`、`internal/daemon/models`、`internal/daemon/outbound`。依据：[M1 计划](../m1/01-plan.md) §6、§8。

## Provider（`providers.json`）

字段见 `pkg/api.Provider`。要点：

- **id**：`[a-z0-9-]{1,32}`，不能是 `group`、`auto`，也不能和插件 id 相同（`Store.Reserved`，由插件宿主提供，见 [plugins.md](plugins.md)）。改名用 `PUT` 带新的 `id`；内部还有一个不变的 `uid`，后台刷新按它找回 provider，改名期间的刷新不会落到别的 provider 上。
- **端点**：每种协议一个 base URL，拼接规则：`chat` + `/chat/completions`，`responses` + `/responses`，`anthropic` + `/v1/messages`，`gemini` + `/models/<模型>:generateContent`。W5 的转发按同样的规则拼。
- **key**：`enc:v1:` 加密存储（`secret.key`）。响应里只有末尾 4 位。`PUT` 按 id 对应：不带 secret 的保留原值，带了才覆盖；新 key 没有 id，必须带 secret；请求里没有出现的删除。解不开的 key（`secret.key` 换过）标为 `undecryptable`，原密文保留，重新填写时才覆盖；Daemon 照常启动。
- **代理**：空表示跟随环境变量（`HTTPS_PROXY` / `HTTP_PROXY` / `NO_PROXY`，这两个都没有时读 `ALL_PROXY`），`direct` 表示不走代理，或者一个 `http://`、`https://`、`socks5://` 地址。地址里有密码时整段加密存储，响应里密码显示为 `***`；`PUT` 原样带回这个打了码的值表示不变。
- **并发修改**：每次用户修改 `revision` 加一，`PUT` 必须带读到的 `revision`，不一致返回 `409 revision_conflict`。后台刷新模型列表不改 `revision`。

## 出站请求

都经 `internal/daemon/outbound` 的客户端发出（推理转发、拉模型列表、测试连接、模型目录，以及插件的 `Host.HTTPClient()`）。没有设 `User-Agent` 的请求带 `birdie/<版本>`；已经设了的不动（例如 Codex 插件按厂商的要求自称 Codex CLI）。

推理转发在两种情况下改为转发 Agent 自己的 `User-Agent`，因为有的中转站只放行官方客户端（参照 magpie）：

- Claude Code（`User-Agent` 是 `claude-cli/…`）访问 Anthropic 协议的上游；
- Codex（`User-Agent` 或 `originator` 以 `codex` 开头）访问 Chat 或 Responses 协议的上游。

只转发 `User-Agent` 这一个头；provider 的自定义 header 里设了 `User-Agent` 时以它为准。代码在 `internal/daemon/gateway/useragent.go`。

## 模型列表

- 来源：厂商的 `/models`。协议按端点自动选（chat / responses → anthropic → gemini）；Google 预设用 Gemini 原生的 `models` 接口（会去掉 `models/` 前缀，只留支持 `generateContent` 的）。Anthropic 和 Gemini 的列表会翻页。
- 厂商没有可用 `/models` 的套餐（火山方舟 Coding Plan），预设给定固定的列表。
- 明显不是对话模型的（embedding、tts、whisper、dall-e、moderation、rerank……）过滤掉。
- 合并：列表来的模型换成新列表，各自的“禁用”保留；手动添加的不动。`PUT` 里出现、但不在厂商列表里的模型当作手动添加。
- 时机：创建时、端点 / key / 代理 / 预设变了的修改时同步拉一次（最多 15 秒，失败不影响保存，原因记在 `modelsError`）；之后后台每 6 小时；`POST /providers/{id}/models/refresh` 立即刷新。

## 测试连接

`POST /providers/{id}/test`：对每个启用的 key（或指定的 key）请求模型列表；有固定列表的预设改为对第一个启用的模型发一条最短的对话（max tokens 1）。返回状态码、耗时和上游错误原文（截断到 500 字符）。探测请求不计费这一条等 W9 的用量账本。

## 预设

13 个：Anthropic、OpenAI、Google Gemini、DeepSeek、Kimi（国际 / 国内）、智谱（按量 / Coding Plan）、MiniMax（国际 / 国内）、火山方舟（按量 / Coding Plan）、百炼 DashScope（国内 / 国际）、OpenRouter、Ollama、LM Studio、自定义端点。端点取自 magpie 快照 `6dbd6e5` 的 `internal/provider/presets.go`。唯一的例外是 Google 的 `gemini` 端点：magpie 的预设里没有，取自 Google 的官方文档。

## 模型目录（W8）

- 数据来自 models.dev 的 `api.json`，精简成需要的字段：名称、推理 / 档位、工具调用、模态、上下文（`limit.input`，没有时 `limit.context`）、输出上限、价格（每百万 token 美元）。
- **启动**：读缓存 `<cache-dir>/catalog/models-dev.json`；没有或读不出时用编进二进制的兜底快照 `bundled.json.gz`（约 20 KB，只含预设对应的 19 家，`go generate ./internal/daemon/catalog` 重新生成）。缓存可以丢，读不出时当作没有。
- **更新**：后台在缓存超过一天（或还在用兜底快照）时下载，之后每小时检查一次；带 `If-None-Match`；下载走 `stall`（30 秒没有数据就中止）；少于 5 个 provider 的结果不采用。失败时保留原来的目录。`POST /api/v1/catalog/refresh` 立即更新，`GET /api/v1/catalog` 看来源和规模。
- **地址**：`--catalog-url` / `BIRDIE_CATALOG_URL`，默认 `https://models.dev/api.json`，可以换成镜像；`off` 表示不联网（测试和离线环境）。程序里直接构造的 `Config` 留空时也当作 `off`，测试忘了设不会联网。
- **查找**：先查预设对应的 models.dev provider，再查几家厂商自己（Anthropic、OpenAI、Google、DeepSeek……），再查任意一家；带 `vendor/` 前缀的 id 找不到时去掉前缀再找；大小写不敏感作为最后的兜底。

## `GET /api/v1/models`

启用的 provider 里启用的模型，`id` 是客户端请求时写的 `<provider>/<model>`，带目录元数据（`known` 表示目录里有），价格已乘上 provider 的 `priceRate`。插件账号的模型也在其中（`kind: plugin`，不带价格，见 [plugins.md](plugins.md)）；路由组和自动发现组也在其中（`kind: group` / `auto`，见 [groups.md](groups.md)）。

## 测试

假厂商（OpenAI、Anthropic 翻页、Gemini 原生）、假 models.dev（含 304、500、太小、HTML、停滞）、假 HTTP 代理（验证 provider 代理、`ALL_PROXY` 和 `direct`），全部是 httptest，不联网。实现时另外用真实的 models.dev 和真实的 birdied 进程手动走过一遍（见提交说明）。
