package gateway

import (
	"net/http"
	"strings"

	"github.com/jorben/birdie/internal/daemon/wire"
)

// 发给上游的 User-Agent：默认是 birdie/<版本>（outbound 补上）。两种情况转发 Agent 自己的
// User-Agent，因为有的中转站只放行官方客户端（参照 magpie gateway.go 的 claudeCodeUA、fromCodex）：
//   - Claude Code（User-Agent 是 claude-cli/…）访问 Anthropic 协议的上游；
//   - Codex（User-Agent 或 originator 以 codex 开头）访问 Chat 或 Responses 协议的上游。
//
// 只转发 User-Agent，不转发别的请求头。provider 的自定义 header 里设了 User-Agent 时以它为准。

// claudeCodeUA 报告 User-Agent 是不是 Claude Code 的。
func claudeCodeUA(ua string) bool { return strings.HasPrefix(ua, "claude-cli/") }

// codexClient 报告请求是不是 Codex 发的（CLI 的 codex_cli_rs/…、桌面端的 Codex Desktop/…）。
func codexClient(h http.Header) bool {
	for _, v := range []string{h.Get("User-Agent"), h.Get("originator")} {
		if strings.HasPrefix(strings.ToLower(v), "codex") {
			return true
		}
	}
	return false
}

// agentUA 是要转发给协议 up 的上游的 Agent User-Agent；不转发时为空。
func agentUA(in http.Header, up wire.Proto) string {
	ua := in.Get("User-Agent")
	switch {
	case ua == "":
		return ""
	case up == wire.Anthropic && claudeCodeUA(ua):
		return ua
	case (up == wire.Chat || up == wire.Responses) && codexClient(in):
		return ua
	}
	return ""
}
