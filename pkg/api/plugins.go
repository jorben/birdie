package api

import (
	"time"

	"github.com/jorben/birdie/pkg/plugin/decl"
)

// 插件和订阅账号（docs/m1/01-plan.md §8.2、§9）。
const (
	CapPlugins  = "plugins"
	CapAccounts = "accounts"

	// EventAccountChanged：账号状态变了，包括授权完成或失败（data 是 AccountChanged）
	EventAccountChanged = "account.changed"
	// EventPluginProgress：插件推送的进度（data 是 PluginProgress）
	EventPluginProgress = "plugin.progress"
)

// 错误码。
const (
	CodePluginUnconfirmed = "plugin_unconfirmed" // 插件还没确认（D26）
	CodePluginDisabled    = "plugin_disabled"
	CodePluginIDConflict  = "plugin_id_conflict" // 插件 id 和已有 provider 相同
	CodePluginError       = "plugin_error"       // 插件出错（含 panic、非 https 的授权地址）
	CodeAccountMismatch   = "account_mismatch"   // 重新授权时登录的是另一个账号
	CodeConfirmMismatch   = "confirm_mismatch"   // 要确认的模块或版本和正在运行的不一致
	CodeAuthExpired       = decl.ErrAuthExpired
	CodeStateMismatch     = decl.ErrStateMismatch
	CodeInvalidInput      = decl.ErrInvalidInput
	CodeDeviceUnavailable = decl.ErrDeviceUnavailable
)

// 插件的状态。
const (
	PluginReady       = "ready"
	PluginUnconfirmed = "unconfirmed"
	PluginDisabled    = "disabled"
	PluginConflict    = "conflict" // id 和已有 provider 相同，provider 照常服务
	PluginError       = "error"    // Factory 失败或 panic
)

// Plugin 是 GET /api/v1/plugins 的一项。未确认的插件只有取自 BuildInfo 的字段，没有 Decl。
type Plugin struct {
	ID      string `json:"id"`
	Module  string `json:"module"`
	Version string `json:"version"`
	Sum     string `json:"sum,omitempty"`
	Status  string `json:"status"`
	Enabled bool   `json:"enabled"`
	// Confirmed：所有者确认过这个模块；ConfirmedBy 是 desktop、cli 或 env（BIRDIE_TRUSTED_PLUGINS，不落盘）
	Confirmed   bool      `json:"confirmed"`
	ConfirmedBy string    `json:"confirmedBy,omitempty"`
	ConfirmedAt time.Time `json:"confirmedAt,omitzero"`
	// PreviousVersion：确认之后模块换了版本时，上一次运行的版本（继续服务，只提示）
	PreviousVersion string     `json:"previousVersion,omitempty"`
	Error           string     `json:"error,omitempty"`
	Accounts        int        `json:"accounts"`
	Decl            *decl.Info `json:"decl,omitempty"`
}

// PluginConfirm 是确认请求里的模块和版本，必须和正在运行的一致（D26）。
type PluginConfirm struct {
	Module  string `json:"module"`
	Version string `json:"version"`
}

// PluginUpdate 是 PUT /api/v1/plugins/{id} 的请求体。
type PluginUpdate struct {
	Enabled *bool          `json:"enabled,omitempty"`
	Confirm *PluginConfirm `json:"confirm,omitempty"`
}

// 账号的状态。
const (
	AccountReady       = "ready"
	AccountNeedsReauth = "needs-reauth"
	AccountError       = "error" // 插件最近一次调用出错或 panic；下次成功时恢复
)

// Account 是一个订阅账号（不含凭证）。
type Account struct {
	ID            string         `json:"id"`
	Plugin        string         `json:"plugin"`
	Display       string         `json:"display"`
	Status        string         `json:"status"`
	StatusMessage string         `json:"statusMessage,omitempty"`
	Settings      map[string]any `json:"settings"`             // 不含密文字段
	SecretsSet    []string       `json:"secretsSet,omitempty"` // 已设置的密文字段
	Models        []string       `json:"models"`
	ModelsError   string         `json:"modelsError,omitempty"`
	RefreshAfter  time.Time      `json:"refreshAfter,omitzero"`
	Revision      int64          `json:"revision"`
	CreatedAt     time.Time      `json:"createdAt"`
	UpdatedAt     time.Time      `json:"updatedAt"`
}

// AuthorizeRequest 是 POST /api/v1/accounts/authorize 的请求体。Account 是要重新授权的账号，
// 新增账号时不带。
type AuthorizeRequest struct {
	Plugin  string `json:"plugin"`
	Method  string `json:"method"`
	Account string `json:"account,omitempty"`
}

// AuthStart 是发起授权的响应。Mode 是 paste 或 device；URL 一定是 https://。
type AuthStart struct {
	AuthID       string    `json:"authId"`
	URL          string    `json:"url"`
	Mode         string    `json:"mode"`
	UserCode     string    `json:"userCode,omitempty"`
	Instructions string    `json:"instructions,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt"`
}

// AuthPaste 是 POST /api/v1/accounts/authorize/{authId}/paste 的请求体：浏览器地址栏里的整个
// 地址，或纯授权码。
type AuthPaste struct {
	Input string `json:"input"`
}

// AuthResult 是授权完成的结果。Created 为 false 表示更新了已有的账号（重新授权）。
type AuthResult struct {
	Account Account `json:"account"`
	Created bool    `json:"created"`
}

// AccountSettings 是 PUT /api/v1/accounts/{id}/settings 的请求体。密文字段不出现时保留原值，
// 写 null 时清除；其他字段按请求整体替换。
type AccountSettings struct {
	Settings map[string]any `json:"settings"`
	Revision int64          `json:"revision"`
}

// AccountChanged 是 SSE account.changed 的数据。设备码授权结束时带 AuthID；失败时带 Code 和 Error。
type AccountChanged struct {
	Account string `json:"account,omitempty"`
	Plugin  string `json:"plugin"`
	Status  string `json:"status,omitempty"`
	AuthID  string `json:"authId,omitempty"`
	Created bool   `json:"created,omitempty"`
	Code    string `json:"code,omitempty"`
	Error   string `json:"error,omitempty"`
}

// PluginProgress 是 SSE plugin.progress 的数据。
type PluginProgress struct {
	Plugin   string        `json:"plugin"`
	Account  string        `json:"account,omitempty"`
	Progress decl.Progress `json:"progress"`
}
