#!/bin/sh
# run-w8.sh <agent id> <birdie 模型>：M2 W8 的真实 Agent 验收（docs/m2/01-plan.md §9）。
# 在新容器里放一份用户自己的配置，用 agentwire（桌面端同一套代码）把 Agent 接到 bd-w8 上，让它跑
# “运行、修两处 bug、再运行”的任务，再断开，比较配置和接入前是否逐字节一致。
# 容器和 bd-w8 共用网络命名空间（agy 对非本机地址要求 https）；管理 header 在 /tmp/w8/wire.env（0600）。
agent="$1"; model="$2"
docker rm -f bd-w8-agent >/dev/null 2>&1
docker create --name bd-w8-agent --network container:bd-w8 --env-file /tmp/w8/wire.env birdie-agent-test:w8 sh -c '
agent="$0"; model="$1"
task="calc.js has two bugs: add subtracts and mul adds. Run it with node, fix both bugs by editing the file, run it again, and reply with the output of the second run only."
mkdir -p /work/proj && cd /work/proj
printf "function add(a, b) {\n  return a - b;\n}\n\nfunction mul(a, b) {\n  return a + b;\n}\n\nconsole.log(add(2, 3), mul(2, 3));\n" > calc.js
case "$agent" in
claude-code) d=~/.claude; files="settings.json"; mkdir -p $d; printf "{\n  \"permissions\": {\"allow\": [\"Bash(ls)\"]},\n  \"env\": {\"DISABLE_TELEMETRY\": \"1\"}\n}\n" > $d/settings.json ;;
codex) d=~/.codex; files="config.toml birdie-models.json"; mkdir -p $d; printf "# mine\napproval_policy = \"never\"\n" > $d/config.toml ;;
opencode) d=~/.config/opencode; files="opencode.json opencode.jsonc"; mkdir -p $d; printf "{\n  // mine\n  \"\$schema\": \"https://opencode.ai/config.json\",\n  \"theme\": \"tokyonight\"\n}\n" > $d/opencode.json ;;
agy) d=~/.gemini/antigravity-cli; files="settings.json birdie.env birdie-settings.json"; mkdir -p $d; printf "{\"model\": \"gemini-3-pro\"}\n" > $d/settings.json ;;
esac
# 只比较声明里的文件（Agent 运行时自己写的会话、缓存不算）；不存在的记作 absent
# agy 启动时会把它自己的 settings.json 重新排版（内容不变）：那是 agy 自己写的，按 JSON 内容比较
snap() { for f in $files; do if [ "$agent/$f" = agy/settings.json ]; then echo "$(jq -cS . "$d/$f") $d/$f"; elif [ -f "$d/$f" ]; then sha256sum "$d/$f"; else echo "absent $d/$f"; fi; done; }
snap > /tmp/before.txt
out=$(/tmp/agentwire connect "$agent" "$model") || exit 1
echo "$out"
case "$agent" in
claude-code) timeout 500 claude -p --dangerously-skip-permissions --max-turns 15 "$task" 2>&1 | grep -v "recognize the model\|unrecognized_model" | tail -6 ;;
codex) timeout 500 codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox "$task" 2>&1 | tail -4 ;;
opencode) timeout 500 opencode run "$task" 2>&1 | tail -8 ;;
agy) line=$(echo "$out" | sed -n "s/^launch: //p"); line="${line%)} --dangerously-skip-permissions -p \"\$task\")"; echo "+ $line"; export task; timeout 500 sh -c "$line" 2>&1 | tail -8 ;;
esac
echo "--- task exit=$?"
/tmp/agentwire status "$agent"
echo "== node calc.js: $(node calc.js)"
echo "== declared files before disconnect:"; for f in $files; do [ -f "$d/$f" ] && { echo "-- $f"; grep -v KEY "$d/$f" | head -c 600; echo; }; done
/tmp/agentwire disconnect "$agent"
snap > /tmp/after.txt
if diff /tmp/before.txt /tmp/after.txt; then echo "== config restored byte for byte"; else echo "== CONFIG DIFFERS"; fi
' "$agent" "$model" >/dev/null
docker cp /tmp/w8/agentwire bd-w8-agent:/tmp/agentwire
timeout 700 docker start -a bd-w8-agent
