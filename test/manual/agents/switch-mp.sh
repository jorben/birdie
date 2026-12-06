#!/bin/sh
# switch-mp.sh <anthropic|responses|gemini|chat>：把 birdie 里 mp 的端点换成只有这一种协议
set -e
H="$(cat /tmp/bdagent/hdr.txt)"; A=http://127.0.0.1:3566/api/v1; B=http://host.docker.internal:3425
case "$1" in
anthropic) ep="{\"anthropic\":\"$B\"}";;
responses) ep="{\"responses\":\"$B/v1\"}";;
gemini)    ep="{\"gemini\":\"$B/v1beta\"}";;
chat)      ep="{\"chat\":\"$B/v1\"}";;
esac
p=$(curl -s -H "$H" $A/providers/mp)
spec=$(echo "$p" | jq -c --argjson ep "$ep" '{id, name, endpoints: $ep, keys: [.keys[] | {id}], models: [{id: "group/gpt-6-luna"}, {id: "group/claude-sonnet-5-5"}], revision}')
curl -s -H "$H" -X PUT $A/providers/mp -d "$spec" | jq -c '{endpoints, revision, modelsError}'
