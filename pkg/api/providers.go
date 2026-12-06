package api

import (
	"encoding/json"
	"time"
)

// 管理面能力（W4、W8）。
const (
	CapProviders = "providers"
	CapModels    = "models"
)

// 错误码（W4）。
const (
	CodeRevisionConflict = "revision_conflict" // PUT 带的 revision 和当前的不一致，重新读取后再改
	CodeIDConflict       = "id_conflict"       // provider id 已被占用或是保留字
	CodeInUse            = "in_use"            // 被别的资源引用（如路由组），不能删除
	CodeUpstream         = "upstream_error"    // 访问上游（厂商、models.dev）失败
)

// Endpoints 是每种协议的 base URL：
//
//	chat      <base>/chat/completions          （如 https://api.openai.com/v1）
//	responses <base>/responses                 （如 https://api.openai.com/v1）
//	anthropic <base>/v1/messages               （如 https://api.anthropic.com）
//	gemini    <base>/models/<模型>:generateContent（如 https://generativelanguage.googleapis.com/v1beta）
type Endpoints struct {
	Chat      string `json:"chat,omitempty"`
	Responses string `json:"responses,omitempty"`
	Anthropic string `json:"anthropic,omitempty"`
	Gemini    string `json:"gemini,omitempty"`
}

// Provider 是 GET /api/v1/providers 里的一个 provider。响应里永远不出现凭证原文。
type Provider struct {
	ID                 string            `json:"id"`
	Name               string            `json:"name"`
	Preset             string            `json:"preset,omitempty"`
	Region             string            `json:"region,omitempty"`
	Endpoints          Endpoints         `json:"endpoints"`
	Keys               []ProviderKey     `json:"keys"`
	Models             []ProviderModel   `json:"models"`
	Routing            string            `json:"routing"` // order / rotate / smart
	MaxConcurrency     int               `json:"maxConcurrency,omitempty"`
	QueueLimit         int               `json:"queueLimit,omitempty"`
	QueueWait          string            `json:"queueWait,omitempty"` // 如 "30s"
	Headers            map[string]string `json:"headers,omitempty"`
	ExtraBody          json.RawMessage   `json:"extraBody,omitempty"`
	Proxy              string            `json:"proxy,omitempty"` // 地址里的密码显示为 ***
	ProxyUndecryptable bool              `json:"proxyUndecryptable,omitempty"`
	PriceRate          float64           `json:"priceRate"`
	Enabled            bool              `json:"enabled"`
	Revision           int64             `json:"revision"`
	ModelsRefreshedAt  time.Time         `json:"modelsRefreshedAt,omitzero"`
	ModelsError        string            `json:"modelsError,omitempty"` // 最近一次拉模型列表失败的原因
	CreatedAt          time.Time         `json:"createdAt"`
	UpdatedAt          time.Time         `json:"updatedAt"`
}

// ProviderKey 是响应里 provider 的一个 key：没有原文，只有末尾 4 位。
type ProviderKey struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Last4         string `json:"last4,omitempty"`
	Enabled       bool   `json:"enabled"`
	Undecryptable bool   `json:"undecryptable,omitempty"` // secret.key 换过，需要重新填写
}

// ProviderModel 是 provider 的一个模型。
type ProviderModel struct {
	ID       string `json:"id"`
	Listed   bool   `json:"listed,omitempty"` // 来自厂商的 /models（或预设给定的列表）
	Manual   bool   `json:"manual,omitempty"` // 用户手动添加
	Disabled bool   `json:"disabled,omitempty"`
}

// ProviderSpec 是 POST /api/v1/providers 和 PUT /api/v1/providers/{id} 的请求。
//
//   - PUT 必须带读到的 Revision；ID 和路径里的不同时表示改名。
//   - Keys 按 ID 对应：不带 Secret 的保留原值，带了才覆盖；新 key 没有 ID，必须带 Secret；
//     请求里没有出现的 key 删除。
//   - Models：列表来自厂商的模型照旧保留，请求里的 Disabled 决定启用与否；请求里出现、
//     但不在厂商列表里的模型当作手动添加。
//   - Proxy：原样带回响应里那个（密码是 ***）的值表示不变。
//   - Preset 给定、Endpoints 为空时用预设（和 Region）的端点。
type ProviderSpec struct {
	ID             string            `json:"id"`
	Name           string            `json:"name,omitempty"`
	Preset         string            `json:"preset,omitempty"`
	Region         string            `json:"region,omitempty"`
	Endpoints      Endpoints         `json:"endpoints"`
	Keys           []ProviderKeySpec `json:"keys,omitempty"`
	Models         []ProviderModel   `json:"models,omitempty"`
	Routing        string            `json:"routing,omitempty"`
	MaxConcurrency int               `json:"maxConcurrency,omitempty"`
	QueueLimit     int               `json:"queueLimit,omitempty"`
	QueueWait      string            `json:"queueWait,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	ExtraBody      json.RawMessage   `json:"extraBody,omitempty"`
	Proxy          string            `json:"proxy,omitempty"`
	PriceRate      float64           `json:"priceRate,omitempty"` // 0 表示 1
	Enabled        *bool             `json:"enabled,omitempty"`   // 不带时为 true
	Revision       int64             `json:"revision,omitempty"`
}

// ProviderKeySpec 是请求里的一个 key。ID 为空表示新 key（必须带 Secret）；Secret 为空表示
// 保留原值；Enabled 不带时为 true。
type ProviderKeySpec struct {
	ID      string `json:"id,omitempty"`
	Name    string `json:"name,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// ProviderDeleted 是 DELETE /api/v1/providers/{id} 的响应。
type ProviderDeleted struct {
	ID string `json:"id"`
}

// ProviderTest 是 POST /api/v1/providers/{id}/test 的请求；KeyID 为空时测所有启用的 key。
type ProviderTest struct {
	KeyID string `json:"keyId,omitempty"`
}

// ProviderTestResult 是测试连接的结果。
type ProviderTestResult struct {
	Results []KeyTestResult `json:"results"`
}

// KeyTestResult 是一个 key 的测试结果。
type KeyTestResult struct {
	KeyID     string `json:"keyId,omitempty"`
	KeyName   string `json:"keyName,omitempty"`
	OK        bool   `json:"ok"`
	Method    string `json:"method"` // "models"：请求了模型列表；"chat"：发了一条最短的对话
	Status    int    `json:"status,omitempty"`
	LatencyMs int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"` // 上游的错误原文（截断）
}

// Preset 是 GET /api/v1/presets 里的一个预设。
type Preset struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Note        string         `json:"note,omitempty"`
	Docs        string         `json:"docs,omitempty"`
	KeysURL     string         `json:"keysUrl,omitempty"`
	NoKey       bool           `json:"noKey,omitempty"`  // 本地模型：key 可以不填
	Custom      bool           `json:"custom,omitempty"` // 自定义端点：端点由用户填写
	RegionLabel string         `json:"regionLabel,omitempty"`
	Regions     []PresetRegion `json:"regions"`
}

// PresetRegion 是预设的一个区域或套餐（如国内站、国际站、Coding Plan）；第一个是默认。
type PresetRegion struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Endpoints Endpoints `json:"endpoints"`
	Models    []string  `json:"models,omitempty"` // 厂商没有模型列表接口时给定的模型
}

// Model 是 GET /api/v1/models 里的一个可选模型，带目录元数据。
type Model struct {
	ID        string   `json:"id"`                  // 客户端请求时写的名字，如 deepseek/deepseek-v4-pro
	Kind      string   `json:"kind"`                // "provider"（W7 起还有 group、auto，W10 起有 plugin）
	Provider  string   `json:"provider,omitempty"`  // provider id
	Upstream  string   `json:"upstream,omitempty"`  // 发给上游的模型 id
	Name      string   `json:"name,omitempty"`      // 显示名
	Known     bool     `json:"known"`               // 模型目录里有它的元数据
	Context   int      `json:"context,omitempty"`   // 输入上限（token）
	MaxOutput int      `json:"maxOutput,omitempty"` // 输出上限（token）
	Reasoning bool     `json:"reasoning,omitempty"`
	Efforts   []string `json:"efforts,omitempty"`
	ToolCall  bool     `json:"toolCall,omitempty"`
	Input     []string `json:"input,omitempty"` // 输入模态
	Price     *Price   `json:"price,omitempty"` // 已乘上 provider 的 priceRate
}

// Price 是每百万 token 的美元价格。
type Price struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheRead  float64 `json:"cacheRead,omitempty"`
	CacheWrite float64 `json:"cacheWrite,omitempty"`
}

// Catalog 是 GET /api/v1/catalog：模型目录的来源和规模。
type Catalog struct {
	Source    string    `json:"source"` // bundled / cache / models.dev
	FetchedAt time.Time `json:"fetchedAt,omitzero"`
	Providers int       `json:"providers"`
	Models    int       `json:"models"`
	LastError string    `json:"lastError,omitempty"`
}
