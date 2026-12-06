// Package provider 管理 API Key 类的上游 provider（docs/m1/01-plan.md §6）：结构、预设、
// providers.json 的读写（key 和带密码的代理加密存储）、并发修改检测，以及从厂商的 /models
// 拉模型列表和“测试连接”。
package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/internal/daemon/outbound"
	"github.com/jorben/birdie/pkg/api"
)

// 错误。
var (
	ErrNotFound         = errors.New("provider not found")
	ErrRevisionConflict = errors.New("the provider was changed by someone else; read it again and retry")
	ErrIDConflict       = errors.New("provider id is taken or reserved")
	ErrInvalid          = errors.New("invalid provider")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// 路由策略（key 之间的顺序）。
var routings = []string{"order", "rotate", "smart"}

// reservedIDs 是模型名里有特殊含义的前缀，provider 不能用（§7.2）。
var reservedIDs = []string{"group", "auto"}

var idPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Provider 是一个 provider 在内存和 providers.json 里的样子。
type Provider struct {
	UID               string            `json:"uid"` // 内部 id，改名时不变；后台刷新按它找回 provider
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Preset            string            `json:"preset,omitempty"`
	Region            string            `json:"region,omitempty"`
	Endpoints         api.Endpoints     `json:"endpoints"`
	Keys              []Key             `json:"keys"`
	Models            []Model           `json:"models"`
	Routing           string            `json:"routing"`
	MaxConcurrency    int               `json:"maxConcurrency,omitempty"`
	QueueLimit        int               `json:"queueLimit,omitempty"`
	QueueWait         string            `json:"queueWait,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
	ExtraBody         json.RawMessage   `json:"extraBody,omitempty"`
	ProxySealed       string            `json:"proxy,omitempty"` // 带密码时加密存储
	PriceRate         float64           `json:"priceRate"`
	Enabled           bool              `json:"enabled"`
	Revision          int64             `json:"revision"`
	ModelsRefreshedAt time.Time         `json:"modelsRefreshedAt,omitzero"`
	ModelsError       string            `json:"modelsError,omitempty"`
	CreatedAt         time.Time         `json:"createdAt"`
	UpdatedAt         time.Time         `json:"updatedAt"`

	// Plugin 不为空时这是插件宿主给 gateway 的表示（account.Manager.Providers）：每个 key 是一个订阅
	// 账号，请求经插件的 Do 发出，不走 Endpoints。不落盘
	Plugin string `json:"-"`

	proxy              string // 解密后的代理地址
	proxyUndecryptable bool
}

// Key 是 provider 的一个 key。
type Key struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Sealed  string `json:"secret,omitempty"` // enc:v1:…；本地模型可以没有
	Enabled bool   `json:"enabled"`

	plain         string // 解密后的原文
	undecryptable bool
}

// Usable 报告这个 key 能不能用来发请求。
func (k Key) Usable() bool { return k.Enabled && !k.undecryptable }

// Secret 是 key 的原文（只在发请求时用）。
func (k Key) Secret() string { return k.plain }

// Model 是 provider 的一个模型。
type Model struct {
	ID       string `json:"id"`
	Listed   bool   `json:"listed,omitempty"`
	Manual   bool   `json:"manual,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// HTTPClient 返回按这个 provider 的代理设置发请求的客户端（W5 的转发用）。
func (p *Provider) HTTPClient() (*http.Client, error) {
	if p.proxyUndecryptable {
		return nil, errors.New("the provider's proxy can't be decrypted; enter it again")
	}
	return outbound.Client(p.proxy)
}

// Proxy 是解密后的代理设置。
func (p *Provider) Proxy() string { return p.proxy }

// clone 深拷贝，给请求和后台刷新用，不和存储共享切片和 map。
func (p *Provider) clone() *Provider {
	c := *p
	c.Keys = slices.Clone(p.Keys)
	c.Models = slices.Clone(p.Models)
	if p.Headers != nil {
		c.Headers = make(map[string]string, len(p.Headers))
		for k, v := range p.Headers {
			c.Headers[k] = v
		}
	}
	c.ExtraBody = slices.Clone(p.ExtraBody)
	return &c
}

// View 是 provider 给管理 API 的样子：凭证只给末尾 4 位，代理密码换成 ***。
func (p *Provider) View() api.Provider {
	v := api.Provider{
		ID: p.ID, Name: p.Name, Preset: p.Preset, Region: p.Region, Endpoints: p.Endpoints,
		Keys: []api.ProviderKey{}, Models: []api.ProviderModel{}, Routing: p.Routing,
		MaxConcurrency: p.MaxConcurrency, QueueLimit: p.QueueLimit, QueueWait: p.QueueWait,
		Headers: p.Headers, ExtraBody: p.ExtraBody, Proxy: outbound.Redact(p.proxy), ProxyUndecryptable: p.proxyUndecryptable,
		PriceRate: p.PriceRate, Enabled: p.Enabled, Revision: p.Revision,
		ModelsRefreshedAt: p.ModelsRefreshedAt, ModelsError: p.ModelsError, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	for _, k := range p.Keys {
		v.Keys = append(v.Keys, api.ProviderKey{ID: k.ID, Name: k.Name, Last4: last4(k.plain), Enabled: k.Enabled, Undecryptable: k.undecryptable})
	}
	for _, m := range p.Models {
		v.Models = append(v.Models, api.ProviderModel{ID: m.ID, Listed: m.Listed, Manual: m.Manual, Disabled: m.Disabled})
	}
	return v
}

func last4(s string) string {
	if len(s) < 8 {
		return ""
	}
	return s[len(s)-4:]
}

// EnabledModels 是启用的模型 id。
func (p *Provider) EnabledModels() []string {
	var out []string
	for _, m := range p.Models {
		if !m.Disabled {
			out = append(out, m.ID)
		}
	}
	return out
}

// UsableKeys 是能用的 key。
func (p *Provider) UsableKeys() []Key {
	var out []Key
	for _, k := range p.Keys {
		if k.Usable() {
			out = append(out, k)
		}
	}
	return out
}

// noKey 报告 provider 是否可以没有 key（本地模型）。
func (p *Provider) noKey() bool {
	if pr, ok := FindPreset(p.Preset); ok {
		return pr.NoKey || pr.Custom
	}
	return true
}

// presetModels 是预设给定的模型列表（厂商没有可用的 /models 时）。
func (p *Provider) presetModels() []string {
	pr, ok := FindPreset(p.Preset)
	if !ok {
		return nil
	}
	r, ok := pr.region(p.Region)
	if !ok {
		return nil
	}
	return r.Models
}

// CatalogPrefer 是查目录元数据时优先的 models.dev provider。
func (p *Provider) CatalogPrefer() []string {
	if pr, ok := FindPreset(p.Preset); ok {
		return pr.Catalog
	}
	return nil
}

// validateSpec 检查与持久状态无关的字段，并把规范化后的值写回 spec。
func validateSpec(s *api.ProviderSpec) error {
	s.ID = strings.TrimSpace(s.ID)
	if !idPattern.MatchString(s.ID) {
		return invalid("id %q: want 1–32 characters of a-z, 0-9 and '-'", s.ID)
	}
	if slices.Contains(reservedIDs, s.ID) {
		return fmt.Errorf("%w: %q is reserved", ErrIDConflict, s.ID)
	}
	s.Name = strings.TrimSpace(s.Name)
	if len([]rune(s.Name)) > 64 {
		return invalid("name is longer than 64 characters")
	}
	if s.Preset != "" {
		pr, ok := FindPreset(s.Preset)
		if !ok {
			return invalid("unknown preset %q", s.Preset)
		}
		r, ok := pr.region(s.Region)
		if !ok {
			return invalid("preset %s has no region %q", s.Preset, s.Region)
		}
		s.Region = r.ID
		if s.Name == "" && !pr.Custom {
			s.Name = pr.Name
		}
		if s.Endpoints == (api.Endpoints{}) {
			s.Endpoints = r.Endpoints
		}
	} else if s.Region != "" {
		return invalid("region without a preset")
	}
	if s.Name == "" {
		s.Name = s.ID
	}
	for _, e := range []*string{&s.Endpoints.Chat, &s.Endpoints.Responses, &s.Endpoints.Anthropic, &s.Endpoints.Gemini} {
		*e = strings.TrimRight(strings.TrimSpace(*e), "/")
		if *e == "" {
			continue
		}
		u, err := url.Parse(*e)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" {
			return invalid("endpoint %q: want an http(s) base URL without a query", *e)
		}
	}
	if s.Endpoints == (api.Endpoints{}) {
		return invalid("at least one endpoint (chat, responses, anthropic or gemini) is required")
	}
	if s.Routing == "" {
		s.Routing = "order"
	}
	if !slices.Contains(routings, s.Routing) {
		return invalid("routing %q: want order, rotate or smart", s.Routing)
	}
	if s.MaxConcurrency < 0 || s.QueueLimit < 0 {
		return invalid("maxConcurrency and queueLimit can't be negative")
	}
	if s.QueueWait != "" {
		d, err := time.ParseDuration(s.QueueWait)
		if err != nil || d < 0 || d > 10*time.Minute {
			return invalid("queueWait %q: want a duration up to 10m, such as 30s", s.QueueWait)
		}
	}
	for k := range s.Headers {
		if !config.ValidHeaderName(k) {
			return invalid("header name %q", k)
		}
	}
	if len(s.ExtraBody) > 0 {
		var obj map[string]json.RawMessage
		if json.Unmarshal(s.ExtraBody, &obj) != nil {
			return invalid("extraBody must be a JSON object")
		}
		if len(obj) == 0 {
			s.ExtraBody = nil
		}
	}
	if s.PriceRate == 0 {
		s.PriceRate = 1
	}
	if s.PriceRate < 0 || s.PriceRate > 1000 {
		return invalid("priceRate %v: want a positive number", s.PriceRate)
	}
	seen := map[string]bool{}
	for i := range s.Models {
		id := strings.TrimSpace(s.Models[i].ID)
		if id == "" || len(id) > 256 {
			return invalid("model id %q", id)
		}
		if seen[id] {
			return invalid("model %q listed twice", id)
		}
		seen[id] = true
		s.Models[i].ID = id
	}
	for i := range s.Keys {
		s.Keys[i].Name = strings.TrimSpace(s.Keys[i].Name)
		s.Keys[i].Secret = strings.TrimSpace(s.Keys[i].Secret)
	}
	return nil
}
