package api

import "time"

// CapGroups：路由组和自动发现组（/groups）。
const CapGroups = "groups"

// Group 是一个路由组（GET /api/v1/groups）。自动发现组 auto/<model> 是两个以上 provider 都有的同一
// 模型，Auto 为 true，只读，没有 revision 和时间。
type Group struct {
	ID   string `json:"id"` // 客户端请求时写 group/<id>；自动发现组是 auto/<model> 里的 <model>
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
	// Members 按顺序：<provider 或插件 id>/<model>[:<effort>] 或 group/<id>（嵌套）
	Members []string `json:"members"`
	// Routing 是成员的所有 key 之间的顺序策略：order / rotate / smart
	Routing string `json:"routing"`
	Auto    bool   `json:"auto,omitempty"`
	// Missing 是现在解析不了的成员（provider 停用、插件不在了），请求时跳过
	Missing   []string  `json:"missing,omitempty"`
	Revision  int64     `json:"revision,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitzero"`
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
}

// GroupSpec 是 POST /groups、PUT /groups/{id} 的请求体。PUT 必须带读到的 Revision；ID 和路径里的
// 不同时改名，其他组里引用它的成员一起改。
type GroupSpec struct {
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"`
	Note     string   `json:"note,omitempty"`
	Members  []string `json:"members"`
	Routing  string   `json:"routing,omitempty"`
	Revision int64    `json:"revision,omitempty"`
}

// GroupDeleted 是 DELETE /groups/{id} 的响应。
type GroupDeleted struct {
	ID string `json:"id"`
}
