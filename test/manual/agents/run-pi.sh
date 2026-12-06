#!/bin/sh
# run-pi.sh <model>：在新容器里用 pi 跑一个要用工具的任务
docker rm -f bd-pi >/dev/null 2>&1
docker create --name bd-pi --network bd-agent-net --env-file /tmp/bdagent/codex.env birdie-agent-test:pi sh -c '
mkdir -p ~/.pi/agent /work/proj && cp /tmp/pi-models.json ~/.pi/agent/models.json && cd /work/proj &&
printf "function add(a, b) {\n  return a - b;\n}\n\nfunction mul(a, b) {\n  return a + b;\n}\n\nconsole.log(add(2, 3), mul(2, 3));\n" > calc.js &&
timeout 500 pi --print --no-session --provider birdie --model "$0" --thinking low "calc.js has two bugs: add subtracts and mul adds. Run it with node, fix both bugs by editing the file, run it again, and reply with the output of the second run only." 2>&1 | tail -20
echo "--- exit=$?"; echo "== calc.js"; cat calc.js' "$1" >/dev/null
docker cp /tmp/bdagent/pi-models.json bd-pi:/tmp/pi-models.json
timeout 600 docker start -a bd-pi
