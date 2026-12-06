// Package api 是 birdied 管理 API 的契约（architecture.md §4.2）：请求和响应的 Go 类型。
// 桌面端（M2）和 pkg/client 直接用它。它只依赖标准库和 pkg/plugin/decl（internal/deptest 守住）。
//
// 字段用 camelCase，时间用 RFC 3339。M1–M2 期间 Version 是 0.x，不承诺兼容（docs/m1/01-plan.md §8.4）。
package api

import (
	"encoding/json"
	"time"
)

// Version 是管理 API 的版本（主版本.次版本）。M2 期间是 0.x：每次改动管理 API（包括控制 socket）
// 的形状都把次版本加一，桌面端要求和本地 Daemon 完全一致（docs/m2/01-plan.md §4.4、§5.8）。
//
//	0.1  M1
//	0.2  GET /keys 的 lastUsedAt；控制 socket 的 POST /control/v1/stop
//	0.3  /usage/* 的 tz 也认 ±HH:MM 偏移
const Version = "0.3"

// Prefix 是管理 API 的路径前缀。
const Prefix = "/api/v1"

// 管理面能力，出现在 Info.Capabilities 里；桌面端据此显示或隐藏功能。
const (
	CapAdminHeaders = "admin-headers"
	CapKeys         = "keys"
	CapEvents       = "events"
)

// Health 是两个端口上免认证的 GET /healthz 的响应（D36）。
type Health struct {
	InstanceID string `json:"instanceId"`
	Plane      string `json:"plane"` // "inference" 或 "admin"
}

// 端口类型。
const (
	PlaneInference = "inference"
	PlaneAdmin     = "admin"
)

// Info 是 GET /api/v1/info。
type Info struct {
	Version         string        `json:"version"`
	APIVersion      string        `json:"apiVersion"`
	Capabilities    []string      `json:"capabilities"`
	InstanceID      string        `json:"instanceId"`
	Hostname        string        `json:"hostname"`
	InferenceURL    string        `json:"inferenceURL"`    // 没设 --public-url 且监听通配地址时为空
	InferenceListen string        `json:"inferenceListen"` // 推理端口实际监听的地址
	Build           string        `json:"build"`           // "official" 或 "custom"
	Plugins         []PluginBuild `json:"plugins"`
	AdminGroup      GroupRef      `json:"adminGroup"` // 这次请求用的那组管理 header
}

// Build 的取值。
const (
	BuildOfficial = "official"
	BuildCustom   = "custom"
)

// PluginBuild 是编进二进制的一个插件模块，取自 BuildInfo。
type PluginBuild struct {
	Module  string `json:"module"`
	Version string `json:"version"`
	Sum     string `json:"sum,omitempty"`
}

// GroupRef 指向一组管理 header。
type GroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// AdminHeader 是一组管理 header（不含值）。
type AdminHeader struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Header    string    `json:"header"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
	Env       bool      `json:"env,omitempty"` // 来自 --admin-header / BIRDIE_ADMIN_HEADER
}

// AdminHeaderCreate 是 POST /api/v1/admin-headers 的请求。
type AdminHeaderCreate struct {
	Name   string `json:"name"`
	Header string `json:"header,omitempty"` // 默认 X-Birdie-Admin-Key
}

// AdminHeaderSecret 是新增或轮换后的一组，带明文值；明文只出现这一次。
type AdminHeaderSecret struct {
	AdminHeader
	Value string `json:"value"`
}

// AdminHeaderRemoved 是 DELETE /api/v1/admin-headers/{name} 的响应。
type AdminHeaderRemoved struct {
	AdminHeader AdminHeader `json:"adminHeader"`
	RevokedKeys []Key       `json:"revokedKeys"`
}

// Key 是一个推理面 API Key（不含明文）。
type Key struct {
	ID           string    `json:"id"`
	Owner        string    `json:"owner"`               // 签发它的管理 header 组 id
	OwnerName    string    `json:"ownerName,omitempty"` // 按 owner 现查的组名；组已删除时为空
	OwnerRemoved bool      `json:"ownerRemoved,omitempty"`
	Name         string    `json:"name"`
	Prefix       string    `json:"prefix"`
	Models       []string  `json:"models,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	// LastUsedAt 是最近一次通过认证的时间（推理请求带着它进来）。只在 Daemon 的内存里，重启后、
	// 以及这次启动以来没用过时省略。桌面端用它确认 Agent 的接入生效了（docs/m2/01-plan.md §7.3）。
	LastUsedAt time.Time `json:"lastUsedAt,omitzero"`
}

// KeyCreate 是 POST /api/v1/keys 的请求。owner 由 Daemon 从认证信息里取，不接受客户端自报。
type KeyCreate struct {
	Name   string   `json:"name"`
	Models []string `json:"models,omitempty"`
}

// KeySecret 是新签发的 key，带明文；明文只出现这一次。
type KeySecret struct {
	Key
	Secret string `json:"key"`
}

// KeysRevoked 是按名字吊销（DELETE /api/v1/keys?name=&keep=）的响应。
type KeysRevoked struct {
	Revoked []Key `json:"revoked"`
}

// ErrorResponse 是所有错误的响应体：{"error":{"code":"…","message":"…"}}。
type ErrorResponse struct {
	Error Error `json:"error"`
}

// Error 是一个错误。Code 是稳定的字符串，客户端按它处理；Message 给人看。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// 错误码。
const (
	CodeUnauthorized     = "unauthorized"
	CodeNotFound         = "not_found"
	CodeBadRequest       = "bad_request"
	CodeInvalidArgument  = "invalid_argument"
	CodeNameExists       = "name_exists"
	CodeEnvGroup         = "env_group"
	CodeSelfRemoval      = "self_removal"
	CodeMethodNotAllowed = "method_not_allowed"
	CodeInternal         = "internal"
	// 只出现在控制 socket 上：子命令和 Daemon 的控制协议版本不一致。
	CodeProtocolMismatch = "protocol_mismatch"
)

// Event 是 GET /api/v1/events（SSE）里的一条事件。
type Event struct {
	ID   uint64          `json:"id"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// 事件类型。
const (
	EventConfigChanged = "config.changed"
	EventPing          = "ping"
	// EventResync：服务端补不上客户端错过的事件，客户端要重新拉取全部数据。
	EventResync = "resync"
)

// ConfigChanged 是 config.changed 的数据。
type ConfigChanged struct {
	Resource string `json:"resource"` // "admin-headers"、"keys" …
}

// 控制 socket（本机运维子命令用，docs/m1/01-plan.md §5.4）。
const (
	ControlPrefix         = "/control/v1"
	ControlProtocol       = "1"
	ControlProtocolHeader = "X-Birdie-Control-Protocol"
)

// ControlStopping 是控制 socket 上 POST /control/v1/stop 的响应（202）：Daemon 开始优雅退出，
// 和收到 SIGTERM 一样等进行中的请求，最多 --shutdown-timeout。客户端等控制 socket 不再应答，
// 才算退出完成。
type ControlStopping struct {
	ProcessID  int    `json:"pid"`
	InstanceID string `json:"instanceId"`
}

// ControlVersion 是控制 socket 上 GET /control/v1/version 的响应。
type ControlVersion struct {
	Protocol      string    `json:"protocol"`
	Version       string    `json:"version"`
	APIVersion    string    `json:"apiVersion"`
	Build         string    `json:"build"`
	InstanceID    string    `json:"instanceId"`
	Listen        string    `json:"listen"`
	AdminListen   string    `json:"adminListen"`
	StartedAt     time.Time `json:"startedAt"`
	AdminHeaders  int       `json:"adminHeaders"` // 管理 header 的组数，0 时提示生成第一组
	GoVersion     string    `json:"goVersion,omitempty"`
	ProcessID     int       `json:"pid"`
	ControlSocket string    `json:"controlSocket"`
}
