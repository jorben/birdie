#!/bin/sh
# 用 curl 把管理 API v1 的每个接口走一遍（M1 完成标准第 2 条，docs/m1/08-acceptance.md）。
#
# 需要 curl 和 jq。对一个正在运行的 birdied 执行，建的东西都带 walk- 前缀，结束时删掉。
#
#   ADMIN=http://127.0.0.1:3526        管理端口
#   INFERENCE=http://127.0.0.1:3525    推理端口
#   HEADER='X-Birdie-Admin-Key: …'     一组管理 header（birdied admin-header add <name> 的输出）
#   VENDOR=http://127.0.0.1:8080/v1    一个 OpenAI 兼容的 Chat 端点（Ollama、LM Studio、假厂商都行）
#   VENDOR_KEY=sk-…                    它的 key（本地模型随便写）
#   MODEL=…                            它的一个模型 id
#
#   sh test/manual/curl-walkthrough.sh
#
# 插件授权（/accounts/authorize…）要真实的插件和人在浏览器里登录，这里只读 /plugins 和 /accounts；
# 授权的完整流程见 test/e2e/plugins_test.go 和 docs/m1/07-codex-prototype.md。
set -eu

: "${ADMIN:?set ADMIN}" "${INFERENCE:?set INFERENCE}" "${HEADER:?set HEADER}" "${VENDOR:?set VENDOR}" "${VENDOR_KEY:?set VENDOR_KEY}" "${MODEL:?set MODEL}"
A="$ADMIN/api/v1"
TAG="walk-$(date +%s)"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT
PASS=0

# call METHOD PATH EXPECTED [BODY]：EXPECTED 可以是 200 或 200|502；响应体在 $TMP/out
call() {
	method=$1 path=$2 want=$3
	if [ $# -ge 4 ]; then
		code=$(curl -s -o "$TMP/out" -w '%{http_code}' -X "$method" -H "$HEADER" -H 'Content-Type: application/json' --data-binary "$4" "$A$path")
	else
		code=$(curl -s -o "$TMP/out" -w '%{http_code}' -X "$method" -H "$HEADER" "$A$path")
	fi
	case "|$want|" in
	*"|$code|"*) PASS=$((PASS + 1)); printf 'ok   %-6s %-52s %s\n' "$method" "$path" "$code" ;;
	*) printf 'FAIL %-6s %-52s %s (want %s)\n' "$method" "$path" "$code" "$want"; cat "$TMP/out"; echo; exit 1 ;;
	esac
}
j() { jq -r "$1" "$TMP/out"; }

# expect NAME CODE WANT：不经 call 的检查（不带管理 header 的、推理端口的）
expect() {
	if [ "$2" = "$3" ]; then
		PASS=$((PASS + 1)); printf 'ok   %-59s %s\n' "$1" "$2"
	else
		printf 'FAIL %-59s %s (want %s)\n' "$1" "$2" "$3"; cat "$TMP/out" 2>/dev/null; echo; exit 1
	fi
}

echo "== health and auth"
expect "GET    /healthz (no header)" "$(curl -s -o /dev/null -w '%{http_code}' "$ADMIN/healthz")" 200
expect "GET    /info (no header)" "$(curl -s -o /dev/null -w '%{http_code}' "$A/info")" 401
call GET /info 200
expect "GET    /events (SSE, read for 2 s)" "$(curl -s -m 2 -o /dev/null -w '%{http_code}' -H "$HEADER" "$A/events" || true)" 200

echo "== admin headers"
call GET /admin-headers 200
call POST /admin-headers 201 "{\"name\":\"$TAG\"}"
call POST "/admin-headers/$TAG/rotate" 200
call DELETE "/admin-headers/$TAG?revokeKeys=true" 200

echo "== API keys"
call POST /keys 201 "{\"name\":\"$TAG\"}"
OLD=$(j .id)
call POST /keys 201 "{\"name\":\"$TAG\"}"
NEW=$(j .id) KEY=$(j .key)
call GET /keys 200
call DELETE "/keys?name=$TAG&keep=$NEW" 200
[ "$(j '.revoked[0].id')" = "$OLD" ] || { echo "FAIL the old key wasn't revoked"; exit 1; }

echo "== providers, presets, models, catalog"
call GET /presets 200
call POST /providers 201 "{\"id\":\"$TAG\",\"endpoints\":{\"chat\":\"$VENDOR\"},\"keys\":[{\"name\":\"k1\",\"secret\":\"$VENDOR_KEY\"}],\"models\":[{\"id\":\"$MODEL\"}]}"
REV=$(j .revision) PKEY=$(j '.keys[0].id')
call GET /providers 200
call GET "/providers/$TAG" 200
call PUT "/providers/$TAG" 200 "{\"id\":\"$TAG\",\"endpoints\":{\"chat\":\"$VENDOR\"},\"keys\":[{\"id\":\"$PKEY\"}],\"models\":[{\"id\":\"$MODEL\"}],\"routing\":\"rotate\",\"revision\":$REV}"
call PUT "/providers/$TAG" 409 "{\"id\":\"$TAG\",\"endpoints\":{\"chat\":\"$VENDOR\"},\"keys\":[{\"id\":\"$PKEY\"}],\"revision\":$REV}"
call POST "/providers/$TAG/test" 200 '{}'
call POST "/providers/$TAG/models/refresh" 200
call GET /models 200
call GET /catalog 200
call POST /catalog/refresh "200|502"

echo "== groups"
call POST /groups 201 "{\"id\":\"$TAG\",\"members\":[\"$TAG/$MODEL\"]}"
call GET /groups 200
call GET "/groups/$TAG" 200
call PUT "/groups/$TAG" 200 "{\"members\":[\"$TAG/$MODEL\"],\"routing\":\"rotate\",\"revision\":1}"
call DELETE "/providers/$TAG" 409

echo "== one request through the inference plane"
code=$(curl -s -o "$TMP/out" -w '%{http_code}' -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
	--data-binary "{\"model\":\"group/$TAG\",\"messages\":[{\"role\":\"user\",\"content\":\"Say ok.\"}]}" "$INFERENCE/v1/chat/completions")
expect "POST   /v1/chat/completions (model group/$TAG)" "$code" 200

echo "== routing, usage, settings"
call GET "/routes?limit=5" 200
call GET /rests 200
call DELETE "/rests/$TAG/none" 404
call GET /concurrency 200
call GET "/usage/summary?by=model,provider&tz=Asia/Shanghai" "200|503"
call GET "/usage/records?limit=5" 200
call GET /settings 200
S=$(cat "$TMP/out")
call PUT /settings 200 "$(echo "$S" | jq -c '{firstByteTimeout, usageRetentionMonths, revision}')"

echo "== plugins and accounts"
call GET /plugins 200
call GET /accounts 200

echo "== clean up"
call DELETE "/groups/$TAG" 200
call DELETE "/providers/$TAG" 200
call DELETE "/keys/$NEW" 200

echo "passed: $PASS checks"
