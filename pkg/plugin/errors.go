package plugin

import (
	"errors"
	"time"

	"github.com/jorben/birdie/pkg/plugin/decl"
)

// ErrUnauthorized：凭证（access token）失效。Do 返回它时宿主刷新一次再重试；Refresh 返回它时
// 账号要重新授权。
var ErrUnauthorized = errors.New("plugin: unauthorized")

// Error 是统一错误：Code 是 decl.Err* 之一，桌面端据此提示；Message 是给人看的原文。
type Error struct {
	Code    string
	Message string
	// RetryAfter：额度用完时多久后恢复，0 表示不知道
	RetryAfter time.Duration
	Err        error
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// NeedsReauth 是“凭证失效，要重新授权”。
func NeedsReauth(msg string) error { return &Error{Code: decl.ErrNeedsReauth, Message: msg} }

// QuotaExhausted 是“额度用完”；retryAfter 为 0 表示不知道什么时候恢复。
func QuotaExhausted(msg string, retryAfter time.Duration) error {
	return &Error{Code: decl.ErrQuotaExhausted, Message: msg, RetryAfter: retryAfter}
}

// Refused 是“厂商拒绝”。
func Refused(msg string) error { return &Error{Code: decl.ErrRefused, Message: msg} }

// DeviceUnavailable 是“厂商暂不接受设备码”，桌面端据此提示改用 paste。
func DeviceUnavailable(msg string) error {
	return &Error{Code: decl.ErrDeviceUnavailable, Message: msg}
}

// AuthExpired 是“授权码或设备码过期”。
func AuthExpired(msg string) error { return &Error{Code: decl.ErrAuthExpired, Message: msg} }

// CodeOf 返回 err 的统一错误码；ErrUnauthorized 算作 needs_reauth，其他错误为空。
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if errors.Is(err, ErrUnauthorized) {
		return decl.ErrNeedsReauth
	}
	return ""
}
