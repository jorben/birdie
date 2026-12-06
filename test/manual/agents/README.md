# 在容器里用真实 Agent 验收

M1 完成标准第 1 条：Claude Code 和 Codex CLI 经 birdied 对话（docs/m1/08-acceptance.md）。2026-12-06 的做法：

```sh
# 镜像：node:22 + Claude Code + Codex CLI，非 root
docker build -t birdie-agent-test:local test/manual/agents

# birdied（linux 版；要插件时用 birdie-build，GOOS=linux GOARCH=arm64/amd64）放进容器。
# Docker Desktop 默认不共享 /tmp，用 docker cp 而不是 -v
docker network create bd-agent-net
docker create --name bd-daemon --network bd-agent-net -p 127.0.0.1:3566:3526 \
  -e BIRDIE_DATA_DIR=/home/agent/data --entrypoint /home/agent/birdied birdie-agent-test:local \
  serve --listen 0.0.0.0:3525 --admin-listen 0.0.0.0:3526 --catalog-url off
docker cp ./birdied bd-daemon:/home/agent/birdied && docker start bd-daemon
docker exec bd-daemon /home/agent/birdied admin-header add tester   # 管理端口在本机 127.0.0.1:3566
# 然后用管理 API 加 provider 或授权插件账号，签发一个 key
```

Claude Code（`--env-file`，key 不写在命令行上）：

```
ANTHROPIC_BASE_URL=http://bd-daemon:3525
ANTHROPIC_AUTH_TOKEN=<birdie 签发的 key>
ANTHROPIC_MODEL=<provider>/<model>
ANTHROPIC_DEFAULT_HAIKU_MODEL=<provider>/<model>    # SONNET、OPUS 同理
CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1
```

`claude -p --dangerously-skip-permissions "<要用工具的任务>"`（只在容器里用这个参数）。

Codex CLI 的 `~/.codex/config.toml`：

```toml
model = "<provider>/<model>"
model_provider = "birdie"
[model_providers.birdie]
name = "birdie"
base_url = "http://bd-daemon:3525/v1"
env_key = "BIRDIE_API_KEY"
wire_api = "responses"
```

`codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox "<任务>"`。

pi（`@earendil-works/pi-coding-agent`）：把 `pi-models.json` 复制成容器里的 `~/.pi/agent/models.json`，`BIRDIE_API_KEY` 放在 env 文件里，然后

`pi --print --no-session --provider birdie --model group/gpt-6-luna --thinking low "<任务>"`

`pi-models.json` 里一个模型走 `openai-responses`、一个走 `anthropic-messages`（`baseUrl` 不带 `/v1`）。注意 `group/<id>` 在 birdie 里是 birdie 自己的路由组：要请求上游 magpie 的组，先在 birdie 里建同名的组，成员写 `<provider>/group/<id>`。

Antigravity CLI（agy，取代了 Gemini CLI，只说 Gemini API）：镜像用 `Dockerfile.agy`（在上面的镜像里装 agy）。`~/.gemini/antigravity-cli/settings.json` 设 `"modelProvider": "gemini"`，在 `customModelsConfig.customModels` 里登记 `{"apiProvider": "API_PROVIDER_GOOGLE_GEMINI", "modelName": "<provider>/<model>"}`；env 文件里放 `GEMINI_API_KEY=<birdie 签发的 key>` 和 `GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:3525`。agy 对不在本机的地址要求 https，所以容器用 `--network container:bd-daemon` 和 daemon 共用网络命名空间。然后 `agy --dangerously-skip-permissions --model <登记的名字> -p "<任务>"`（`-p` 后面紧跟提示词）。

`run-pi.sh <model>`、`run-agy.sh <model>`、`run-claude.sh`、`run-codex.sh` 在新容器里用 pi、agy、Claude Code、Codex CLI 跑一个“运行、修两处 bug、再运行”的任务；`switch-mp.sh <chat|anthropic|responses|gemini>` 把 provider `mp` 的端点换成只有那一种协议（这两个脚本里的路径按 2026-12-06 那次的 `/tmp/bdagent` 写死，照着改）。

结束后 `docker rm -f bd-daemon` 会删掉容器里的数据目录（包括插件账号的凭证）。
