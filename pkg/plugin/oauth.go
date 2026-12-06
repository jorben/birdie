package plugin

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"

	"github.com/jorben/birdie/pkg/plugin/decl"
)

// Callback 是从粘贴的内容里取出的授权结果。
type Callback struct {
	Code  string
	State string // 粘贴的是纯授权码时为空
}

// ParseCallback 解析 paste 方式里用户粘贴的原文（docs/m1/01-plan.md §9.1）：
//
//   - 浏览器地址栏里的回调地址（http://localhost:1455/auth/callback?code=…&state=…）：取出 code；
//     state 必须等于 wantState；带 iss（RFC 9207）时必须等于 wantIssuer，没带时不检查；
//     带 error 参数时返回厂商拒绝；
//   - 只有查询串（?code=…&state=… 或 code=…&state=…）：同上；
//   - 页面显示的纯授权码，或 code#state 的形式（# 后面有内容时检查 state）。
//
// wantState 为空时不检查 state；wantIssuer 为空时不检查 iss。
func ParseCallback(input, wantState, wantIssuer string) (Callback, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return Callback{}, &Error{Code: decl.ErrInvalidInput, Message: "nothing was pasted"}
	}
	var q url.Values
	switch {
	case strings.Contains(s, "://"):
		u, err := url.Parse(s)
		if err != nil {
			return Callback{}, &Error{Code: decl.ErrInvalidInput, Message: "the pasted address isn't a URL"}
		}
		q = u.Query()
		// 有的厂商把结果放在 # 后面
		if q.Get("code") == "" && q.Get("error") == "" && u.Fragment != "" {
			q, _ = url.ParseQuery(u.Fragment)
		}
	case strings.HasPrefix(s, "?") || strings.Contains(s, "code=") || strings.Contains(s, "error="):
		q, _ = url.ParseQuery(strings.TrimPrefix(s, "?"))
	default:
		if strings.ContainsAny(s, " \t\r\n") {
			return Callback{}, &Error{Code: decl.ErrInvalidInput, Message: "paste the whole address from the browser, or only the code"}
		}
		code, state, _ := strings.Cut(s, "#")
		if state != "" && wantState != "" && state != wantState {
			return Callback{}, &Error{Code: decl.ErrStateMismatch, Message: "the code belongs to another sign-in; start again"}
		}
		return Callback{Code: code, State: state}, nil
	}
	if e := q.Get("error"); e != "" {
		msg := e
		if d := q.Get("error_description"); d != "" {
			msg += ": " + d
		}
		return Callback{}, &Error{Code: decl.ErrRefused, Message: msg}
	}
	code := q.Get("code")
	if code == "" {
		return Callback{}, &Error{Code: decl.ErrInvalidInput, Message: "the pasted address has no code"}
	}
	state := q.Get("state")
	if wantState != "" && state != wantState {
		return Callback{}, &Error{Code: decl.ErrStateMismatch, Message: "the address belongs to another sign-in (state differs); start again"}
	}
	if iss := q.Get("iss"); iss != "" && wantIssuer != "" && strings.TrimRight(iss, "/") != strings.TrimRight(wantIssuer, "/") {
		return Callback{}, &Error{Code: decl.ErrStateMismatch, Message: "the address was issued by " + iss + ", not " + wantIssuer}
	}
	return Callback{Code: code, State: state}, nil
}

// RandomToken 返回 n 字节随机数的 base64url（state、PKCE verifier 用）。
func RandomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// PKCE 是一对 PKCE 参数（RFC 7636，S256）。
type PKCE struct {
	Verifier  string
	Challenge string
}

// NewPKCE 生成 PKCE 参数。
func NewPKCE() PKCE {
	v := RandomToken(32)
	sum := sha256.Sum256([]byte(v))
	return PKCE{Verifier: v, Challenge: base64.RawURLEncoding.EncodeToString(sum[:])}
}
