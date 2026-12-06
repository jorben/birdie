#!/bin/sh
# run-agy.sh <birdie 模型，如 group/gemini-3-5-flash-lite>：在新容器里用 agy 跑同一个任务。
# agy 只说 Gemini API；和 bd-daemon 共用网络命名空间，经 127.0.0.1:3525 连 birdied（agy 对非本机地址要求 https）
docker rm -f bd-agy >/dev/null 2>&1
docker create --name bd-agy --network container:bd-daemon --env-file /tmp/bdagent/agy.env birdie-agent-test:agy sh -c '
m="$0"; mkdir -p ~/.gemini/antigravity-cli /work/proj && cd /work/proj &&
jq -n --arg m "$m" "{modelProvider: \"gemini\", model: (\"birdie/\" + \$m), customModelsConfig: {customModels: {(\"birdie/\" + \$m): {apiProvider: \"API_PROVIDER_GOOGLE_GEMINI\", modelName: \$m}}}}" > ~/.gemini/antigravity-cli/settings.json &&
printf "function add(a, b) {\n  return a - b;\n}\n\nfunction mul(a, b) {\n  return a + b;\n}\n\nconsole.log(add(2, 3), mul(2, 3));\n" > calc.js &&
timeout ${AGY_TIMEOUT:-500} agy --dangerously-skip-permissions --model "birdie/$m" -p "calc.js has two bugs: add subtracts and mul adds. Run it with node, fix both bugs by editing the file, run it again, and reply with the output of the second run only." 2>&1 | tail -15
echo "--- exit=$?"; echo "== calc.js"; cat calc.js' "$1" >/dev/null
timeout 600 docker start -a bd-agy
