package api

import "time"

// CapRouting：/routes、/rests、/concurrency 和 SSE route 事件。
const CapRouting = "routing"

// EventRoute 是 SSE 里的一条路由 trace（data 是 RouteTrace）。
const EventRoute = "route"

// RouteAttempt 是一次请求里对一个候选（provider 的一个 key）的尝试。
type RouteAttempt struct {
	Provider string `json:"provider"`
	KeyID    string `json:"keyId,omitempty"`
	KeyName  string `json:"keyName,omitempty"`
	// Model 是这次尝试的目标（<provider>/<model>）：路由组、auto/<model> 有多个
	Model string `json:"model,omitempty"`
	// Resting：尝试时它在冷却中（冷却中的候选排在最后，其他都失败时仍会尝试）
	Resting bool `json:"resting,omitempty"`
	// QueuedMs：并发满了，排队等了多久
	QueuedMs  int64  `json:"queuedMs,omitempty"`
	Status    int    `json:"status"`
	Why       string `json:"why,omitempty"` // 失败的分类，见 docs/subsystems/routing.md
	Error     string `json:"error,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
}

// RouteTrace 是一个请求的路由经过（GET /api/v1/routes，内存里保留最近 1000 条）。
type RouteTrace struct {
	RouteID          string         `json:"routeId"`
	T                time.Time      `json:"t"`
	CallerKeyID      string         `json:"callerKeyId,omitempty"`
	CallerKeyName    string         `json:"callerKeyName,omitempty"`
	Protocol         string         `json:"protocol"`
	UpstreamProtocol string         `json:"upstreamProtocol,omitempty"`
	Stream           bool           `json:"stream,omitempty"`
	Requested        string         `json:"requested"`
	Model            string         `json:"model,omitempty"` // 解析后的规范名
	Routing          string         `json:"routing,omitempty"`
	Affinity         string         `json:"affinity,omitempty"` // kept：亲和的 key 排在了最前；空：没有亲和记录
	Attempts         []RouteAttempt `json:"attempts"`
	Status           int            `json:"status"`
	Error            string         `json:"error,omitempty"`
	LatencyMs        int64          `json:"latencyMs"`
	TTFTMs           int64          `json:"ttftMs,omitempty"`
	// Notes：转换时的降级等（推理状态带不回去、关掉了推理……）
	Notes []string `json:"notes,omitempty"`
}

// Rest 是一个 key 的冷却（GET /api/v1/rests）。
type Rest struct {
	Key      string    `json:"key"` // <provider>/<key id>，DELETE /rests/{key} 用它
	Provider string    `json:"provider"`
	KeyID    string    `json:"keyId,omitempty"`
	Why      string    `json:"why"`
	Status   int       `json:"status,omitempty"`
	Message  string    `json:"message,omitempty"`
	Since    time.Time `json:"since"`
	Until    time.Time `json:"until"`
	// Rung：余额不足、认证失败时在冷却阶梯上的位置（0 起）；成功一次后清零
	Rung   int  `json:"rung,omitempty"`
	Active bool `json:"active"`
}

// KeyLoad 是一个 key 正在进行和排队的请求数。
type KeyLoad struct {
	Key      string `json:"key"`
	Provider string `json:"provider"`
	KeyID    string `json:"keyId,omitempty"`
	InFlight int    `json:"inFlight"`
	Queued   int    `json:"queued"`
	Max      int    `json:"max,omitempty"` // 0 表示不限
}

// Concurrency 是 GET /api/v1/concurrency：桌面端升级本地 Daemon 时据此等空闲（D32）。
type Concurrency struct {
	InFlight int       `json:"inFlight"`
	Queued   int       `json:"queued"`
	Keys     []KeyLoad `json:"keys"`
}

// CodeBusy：provider 的 key 都在并发上限，排队也满了或等超时了。
const CodeBusy = "busy"
