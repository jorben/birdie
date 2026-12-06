package api

import "time"

// CapUsage：用量账本和 /usage/*。
const CapUsage = "usage"

// EventUsage 是 SSE 里的一条新用量记录（data 是 UsageRecord）。
const EventUsage = "usage"

// CodeUsageIndexing：Daemon 刚启动，用量聚合还没建好（GET /usage/summary 返回 503）。
const CodeUsageIndexing = "usage_indexing"

// UsageRecord 是用量账本（usage/YYYY-MM.jsonl）里的一行：每次向上游发出的尝试一条，同一请求的
// 多次尝试共用 RouteID（docs/m1/01-plan.md §4.4）。
//
// In 是全部输入 token，包含缓存读写的部分（CacheRead、CacheWrite 是它的子集）；Reasoning 包含在
// Out 里。Cost 是美元，写入时按目录价格 × provider 的 priceRate 算好，价格未知时为 nil（未计价）。
type UsageRecord struct {
	T                time.Time `json:"t"`
	RouteID          string    `json:"routeId"`
	CallerKeyID      string    `json:"callerKeyId,omitempty"`
	CallerKeyName    string    `json:"callerKeyName,omitempty"`
	Protocol         string    `json:"protocol,omitempty"`
	UpstreamProtocol string    `json:"upstreamProtocol,omitempty"`
	Stream           bool      `json:"stream,omitempty"`
	Provider         string    `json:"provider"`
	ProviderKeyID    string    `json:"providerKeyId,omitempty"`
	Account          string    `json:"account,omitempty"`
	Requested        string    `json:"requested,omitempty"`
	Model            string    `json:"model"`
	Served           string    `json:"served,omitempty"`
	In               int       `json:"in"`
	Out              int       `json:"out"`
	CacheRead        int       `json:"cacheRead,omitempty"`
	CacheWrite       int       `json:"cacheWrite,omitempty"`
	Reasoning        int       `json:"reasoning,omitempty"`
	Cost             *float64  `json:"cost,omitempty"`
	LatencyMs        int64     `json:"latencyMs"`
	TTFTMs           int64     `json:"ttftMs,omitempty"`
	Status           int       `json:"status"`
	Error            string    `json:"error,omitempty"`
	Probe            bool      `json:"probe,omitempty"`
}

// UsageTotals 是一组记录的合计。
type UsageTotals struct {
	Requests   int     `json:"requests"`
	Errors     int     `json:"errors"`
	In         int64   `json:"in"`
	Out        int64   `json:"out"`
	CacheRead  int64   `json:"cacheRead"`
	CacheWrite int64   `json:"cacheWrite"`
	Reasoning  int64   `json:"reasoning"`
	Cost       float64 `json:"cost"`
	// Unpriced 是价格未知的成功请求数，它们不计入 Cost
	Unpriced int `json:"unpriced"`
}

// UsageRow 是 GET /usage/summary 的一行：by 里没有的维度为空。
type UsageRow struct {
	Day      string `json:"day,omitempty"` // YYYY-MM-DD，按请求的 tz
	Model    string `json:"model,omitempty"`
	Provider string `json:"provider,omitempty"`
	KeyID    string `json:"keyId,omitempty"`
	KeyName  string `json:"keyName,omitempty"`
	UsageTotals
}

// UsageSummary 是 GET /usage/summary 的响应。
type UsageSummary struct {
	From  time.Time   `json:"from"`
	To    time.Time   `json:"to"`
	TZ    string      `json:"tz"`
	By    []string    `json:"by"`
	Rows  []UsageRow  `json:"rows"`
	Total UsageTotals `json:"total"`
}

// UsageRecords 是 GET /usage/records 的一页，新的在前；NextCursor 为空表示没有更多。
type UsageRecords struct {
	Records    []UsageRecord `json:"records"`
	NextCursor string        `json:"nextCursor,omitempty"`
}
