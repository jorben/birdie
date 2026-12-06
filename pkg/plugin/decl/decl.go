// Package decl 是插件交给桌面端的界面声明（docs/architecture.md §2.6、D27）：纯数据，只依赖标准库。
// pkg/api 直接引用这些类型；桌面端只依赖 pkg/api 和 decl，不 import pkg/plugin 本身。
package decl

import "time"

// 协议：插件收发哪种协议的请求体（docs/m1/01-plan.md §9.1）。
const (
	ProtocolChat      = "chat"
	ProtocolResponses = "responses"
	ProtocolAnthropic = "anthropic"
	ProtocolGemini    = "gemini"
)

// 授权方式的两类（D35）。
const (
	// AuthPaste：用户在浏览器里登录，把最后停留的地址（或页面显示的授权码）粘贴回来
	AuthPaste = "paste"
	// AuthDevice：设备码，用户在浏览器里输入 UserCode；Daemon 在后台等待完成
	AuthDevice = "device"
)

// Info 是插件的基本信息和界面声明。
type Info struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	// Icon 是 SVG 原文，桌面端只当作静态矢量图渲染；最多 32 KB
	Icon string `json:"icon,omitempty"`
	// Protocol 是插件的 Do 收发的协议，ProtocolChat 等之一
	Protocol string       `json:"protocol"`
	Auth     []AuthMethod `json:"auth"`
	Settings []Setting    `json:"settings,omitempty"`
}

// AuthMethod 是一种授权方式。
type AuthMethod struct {
	ID          string `json:"id"`   // Authorize 的 method 参数
	Kind        string `json:"kind"` // AuthPaste 或 AuthDevice
	Label       string `json:"label"`
	Description string `json:"description,omitempty"` // 给用户看的说明（纯文本）
}

// 设置项的类型。
const (
	SettingString = "string"
	SettingNumber = "number"
	SettingBool   = "bool"
	SettingEnum   = "enum"
	// SettingSecret：只写不回显，Daemon 加密保存
	SettingSecret = "secret"
)

// Setting 是账号设置里的一项。
type Setting struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type"`
	Default     any      `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"` // SettingEnum 的取值
	Min         *float64 `json:"min,omitempty"`     // SettingNumber
	Max         *float64 `json:"max,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

// Quota 是账号的额度（可选接口 Quoter）。
type Quota struct {
	Plan      string        `json:"plan,omitempty"`
	Windows   []QuotaWindow `json:"windows"`
	UpdatedAt time.Time     `json:"updatedAt,omitzero"`
}

// QuotaWindow 是一个额度窗口（5 小时、每周……）。
type QuotaWindow struct {
	Name        string    `json:"name"`
	UsedPercent float64   `json:"usedPercent"` // 0–100
	Used        float64   `json:"used,omitempty"`
	Limit       float64   `json:"limit,omitempty"`
	Unit        string    `json:"unit,omitempty"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
}

// Progress 是插件后台任务的进度（SSE plugin.progress）。
type Progress struct {
	Title   string  `json:"title"`
	Percent float64 `json:"percent"` // 0–100；负数表示不确定
	Message string  `json:"message,omitempty"`
	Done    bool    `json:"done,omitempty"`
}

// 统一错误码（plugin.Error 的 Code），桌面端据此显示提示和按钮。
const (
	// ErrNeedsReauth：凭证失效，要重新授权
	ErrNeedsReauth = "needs_reauth"
	// ErrQuotaExhausted：额度用完
	ErrQuotaExhausted = "quota_exhausted"
	// ErrRefused：厂商拒绝（风控、地区、条款）
	ErrRefused = "refused"
	// ErrDeviceUnavailable：厂商暂不接受设备码，改用 paste
	ErrDeviceUnavailable = "device_unavailable"
	// ErrStateMismatch：粘贴的回调地址的 state / iss 对不上（可能是另一次授权的地址）
	ErrStateMismatch = "state_mismatch"
	// ErrAuthExpired：授权码或设备码过期，重新发起
	ErrAuthExpired = "auth_expired"
	// ErrInvalidInput：粘贴的内容里找不到授权码
	ErrInvalidInput = "invalid_input"
)
