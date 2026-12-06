#!/bin/sh
# run-claude.sh：在新容器里用 Claude Code 跑同一个任务（模型见 claude-grp.env）
docker rm -f bd-claude >/dev/null 2>&1
timeout 600 docker run --name bd-claude --network bd-agent-net --env-file /tmp/bdagent/claude-grp.env birdie-agent-test:local sh -c 'mkdir -p /work/proj && cd /work/proj && printf "function add(a, b) {\n  return a - b;\n}\n\nfunction mul(a, b) {\n  return a + b;\n}\n\nconsole.log(add(2, 3), mul(2, 3));\n" > calc.js && timeout 500 claude -p --dangerously-skip-permissions --max-turns 15 "calc.js has two bugs: add subtracts and mul adds. Run it with node, fix both bugs by editing the file, run it again, and reply with the output of the second run only." 2>&1 | grep -v "recognize the model\|unrecognized_model" | tail -8; echo "--- exit=$?"; echo "== calc.js"; cat calc.js'
