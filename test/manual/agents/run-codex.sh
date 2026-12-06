#!/bin/sh
# run-codex.sh：在新容器里用 Codex CLI 跑同一个任务（模型见 codex-grp.toml）
docker rm -f bd-codex >/dev/null 2>&1
docker create --name bd-codex --network bd-agent-net --env-file /tmp/bdagent/codex.env birdie-agent-test:local sh -c 'mkdir -p ~/.codex /work/proj && cp /tmp/codex-config.toml ~/.codex/config.toml && cd /work/proj && printf "function add(a, b) {\n  return a - b;\n}\n\nfunction mul(a, b) {\n  return a + b;\n}\n\nconsole.log(add(2, 3), mul(2, 3));\n" > calc.js && timeout 500 codex exec --skip-git-repo-check --dangerously-bypass-approvals-and-sandbox "calc.js has two bugs: add subtracts and mul adds. Run it with node, fix both bugs by editing the file, run it again, and reply with the output of the second run only." 2>&1 | tail -4; echo "--- exit=$?"; echo "== calc.js"; cat calc.js' >/dev/null
docker cp /tmp/bdagent/codex-grp.toml bd-codex:/tmp/codex-config.toml
timeout 600 docker start -a bd-codex
