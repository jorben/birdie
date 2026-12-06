package api

import "time"

// CapSettings：实例级设置（GET/PUT /api/v1/settings）。
const CapSettings = "settings"

// Settings 是实例级设置（docs/m1/01-plan.md §8.2；M1 只有两项）。
type Settings struct {
	// FirstByteTimeout 是流式请求开始输出前的上限（§7.6），Go 的时长写法（55s、2m），"0" 表示不限。
	// 从没设置过时取启动参数 --first-byte-timeout
	FirstByteTimeout string `json:"firstByteTimeout"`
	// UsageRetentionMonths 是用量账本保留几个月（含当月），0 表示一直保留
	UsageRetentionMonths int       `json:"usageRetentionMonths"`
	Revision             int64     `json:"revision"`
	UpdatedAt            time.Time `json:"updatedAt,omitzero"`
}
