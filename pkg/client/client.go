// Package client 是 birdied 管理 API 的 Go 客户端。M1 给 e2e 测试用，M2 给桌面端用。
// 它只依赖标准库和 pkg/api。
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jorben/birdie/pkg/api"
)

// Client 调用一个实例的管理面。
type Client struct {
	base        string
	header      string
	value       string
	extra       http.Header
	hc          *http.Client
	streamingHC *http.Client
}

// Option 配置 Client。
type Option func(*Client)

// WithHTTPClient 换掉默认的 http.Client（默认带 30 秒超时；事件流不受超时限制）。
func WithHTTPClient(hc *http.Client) Option { return func(c *Client) { c.hc = hc } }

// WithHeader 给每个请求加一个额外的 header，例如反向代理要求的认证（architecture.md D12）。
func WithHeader(name, value string) Option { return func(c *Client) { c.extra.Add(name, value) } }

// New 建一个客户端。baseURL 是管理地址（如 http://127.0.0.1:3526），headerName / headerValue
// 是这台设备的那组管理 header。
func New(baseURL, headerName, headerValue string, opts ...Option) *Client {
	c := &Client{
		base:   strings.TrimSuffix(baseURL, "/"),
		header: headerName, value: headerValue,
		extra:       http.Header{},
		hc:          &http.Client{Timeout: 30 * time.Second},
		streamingHC: &http.Client{},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Error 是管理 API 返回的错误。
type Error struct {
	Status  int
	Code    string // 稳定的错误码，见 api.Code*
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("birdied: %s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// IsCode 报告 err 是不是错误码为 code 的 *Error。
func IsCode(err error, code string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == code
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	for k, vs := range c.extra {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if c.header != "" {
		req.Header.Set(c.header, c.value)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	req, err := c.newRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeResponse(resp, out)
}

func decodeResponse(resp *http.Response, out any) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e api.ErrorResponse
		if json.Unmarshal(raw, &e) != nil || e.Error.Code == "" {
			msg := strings.TrimSpace(string(raw))
			if len(msg) > 300 {
				msg = msg[:300]
			}
			e.Error = api.Error{Code: "http_" + strconv.Itoa(resp.StatusCode), Message: msg}
		}
		return &Error{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Health 调 GET /healthz（不需要管理 header）。
func (c *Client) Health(ctx context.Context) (api.Health, error) {
	var h api.Health
	return h, c.do(ctx, http.MethodGet, "/healthz", nil, &h)
}

// Info 调 GET /api/v1/info。
func (c *Client) Info(ctx context.Context) (api.Info, error) {
	var in api.Info
	return in, c.do(ctx, http.MethodGet, api.Prefix+"/info", nil, &in)
}

// AdminHeaders 列出各组管理 header。
func (c *Client) AdminHeaders(ctx context.Context) ([]api.AdminHeader, error) {
	var out []api.AdminHeader
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/admin-headers", nil, &out)
}

// AddAdminHeader 新增一组；返回值里的 Value 是明文，只出现这一次。
func (c *Client) AddAdminHeader(ctx context.Context, req api.AdminHeaderCreate) (api.AdminHeaderSecret, error) {
	var out api.AdminHeaderSecret
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/admin-headers", req, &out)
}

// RotateAdminHeader 轮换一组的值。
func (c *Client) RotateAdminHeader(ctx context.Context, name string) (api.AdminHeaderSecret, error) {
	var out api.AdminHeaderSecret
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/admin-headers/"+url.PathEscape(name)+"/rotate", nil, &out)
}

// RemoveAdminHeader 删除一组；revokeKeys 时连同它签发的 API Key 一起吊销。
func (c *Client) RemoveAdminHeader(ctx context.Context, name string, revokeKeys bool) (api.AdminHeaderRemoved, error) {
	var out api.AdminHeaderRemoved
	p := api.Prefix + "/admin-headers/" + url.PathEscape(name)
	if revokeKeys {
		p += "?revokeKeys=true"
	}
	return out, c.do(ctx, http.MethodDelete, p, nil, &out)
}

// Keys 列出 API Key。
func (c *Client) Keys(ctx context.Context) ([]api.Key, error) {
	var out []api.Key
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/keys", nil, &out)
}

// IssueKey 签发一个 key；返回值里的 Secret 是明文，只出现这一次。
func (c *Client) IssueKey(ctx context.Context, req api.KeyCreate) (api.KeySecret, error) {
	var out api.KeySecret
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/keys", req, &out)
}

// RevokeKey 吊销一个 key。
func (c *Client) RevokeKey(ctx context.Context, id string) (api.Key, error) {
	var out api.Key
	return out, c.do(ctx, http.MethodDelete, api.Prefix+"/keys/"+url.PathEscape(id), nil, &out)
}

// RevokeKeysByName 吊销本设备名下名字是 name、id 不是 keep 的所有 key。
func (c *Client) RevokeKeysByName(ctx context.Context, name, keep string) ([]api.Key, error) {
	var out api.KeysRevoked
	q := url.Values{"name": {name}}
	if keep != "" {
		q.Set("keep", keep)
	}
	return out.Revoked, c.do(ctx, http.MethodDelete, api.Prefix+"/keys?"+q.Encode(), nil, &out)
}

// EventStream 是 GET /api/v1/events 的事件流。
type EventStream struct {
	body io.ReadCloser
	rd   *bufio.Reader
	// LastID 是收到的最后一条带 id 的事件，重连时传给 Events。
	LastID uint64
}

// Events 打开事件流。lastID 非 0 时带上 Last-Event-ID，服务端补发错过的事件。
func (c *Client) Events(ctx context.Context, lastID uint64) (*EventStream, error) {
	req, err := c.newRequest(ctx, http.MethodGet, api.Prefix+"/events", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if lastID != 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatUint(lastID, 10))
	}
	resp, err := c.streamingHC.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, decodeResponse(resp, nil)
	}
	return &EventStream{body: resp.Body, rd: bufio.NewReader(resp.Body), LastID: lastID}, nil
}

// Next 读下一条事件（包括 ping 和 resync）。流结束时返回 io.EOF。
func (s *EventStream) Next() (api.Event, error) {
	var ev api.Event
	var data []byte
	for {
		line, err := s.rd.ReadString('\n')
		if err != nil {
			if err == io.EOF && line == "" {
				return ev, io.EOF
			}
			if err != io.EOF {
				return ev, err
			}
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if ev.Type == "" && data == nil {
				continue // retry: 之类没有事件的块
			}
			if ev.Type == "" {
				ev.Type = "message"
			}
			ev.Data = json.RawMessage(data)
			if ev.ID != 0 {
				s.LastID = ev.ID
			}
			return ev, nil
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "id":
			ev.ID, _ = strconv.ParseUint(value, 10, 64)
		case "event":
			ev.Type = value
		case "data":
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, value...)
		}
	}
}

// Close 关闭事件流。
func (s *EventStream) Close() error { return s.body.Close() }

// Presets 列出预设。
func (c *Client) Presets(ctx context.Context) ([]api.Preset, error) {
	var out []api.Preset
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/presets", nil, &out)
}

// Providers 列出 provider。
func (c *Client) Providers(ctx context.Context) ([]api.Provider, error) {
	var out []api.Provider
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/providers", nil, &out)
}

// Provider 读一个 provider。
func (c *Client) Provider(ctx context.Context, id string) (api.Provider, error) {
	var out api.Provider
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/providers/"+url.PathEscape(id), nil, &out)
}

// CreateProvider 新建 provider（会同步拉一次模型列表）。
func (c *Client) CreateProvider(ctx context.Context, spec api.ProviderSpec) (api.Provider, error) {
	var out api.Provider
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/providers", spec, &out)
}

// UpdateProvider 修改 provider；spec.Revision 必须是读到的值，否则返回 revision_conflict。
func (c *Client) UpdateProvider(ctx context.Context, id string, spec api.ProviderSpec) (api.Provider, error) {
	var out api.Provider
	return out, c.do(ctx, http.MethodPut, api.Prefix+"/providers/"+url.PathEscape(id), spec, &out)
}

// DeleteProvider 删除 provider。
func (c *Client) DeleteProvider(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, api.Prefix+"/providers/"+url.PathEscape(id), nil, nil)
}

// TestProvider 测试连接；keyID 为空时测所有启用的 key。
func (c *Client) TestProvider(ctx context.Context, id, keyID string) (api.ProviderTestResult, error) {
	var out api.ProviderTestResult
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/providers/"+url.PathEscape(id)+"/test", api.ProviderTest{KeyID: keyID}, &out)
}

// RefreshProviderModels 立即从厂商拉一次模型列表。
func (c *Client) RefreshProviderModels(ctx context.Context, id string) (api.Provider, error) {
	var out api.Provider
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/providers/"+url.PathEscape(id)+"/models/refresh", nil, &out)
}

// Models 列出这个实例所有可选的模型，带目录元数据。
func (c *Client) Models(ctx context.Context) ([]api.Model, error) {
	var out []api.Model
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/models", nil, &out)
}

// Catalog 读模型目录的状态。
func (c *Client) Catalog(ctx context.Context) (api.Catalog, error) {
	var out api.Catalog
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/catalog", nil, &out)
}

// RefreshCatalog 立即从 models.dev 更新模型目录。
func (c *Client) RefreshCatalog(ctx context.Context) (api.Catalog, error) {
	var out api.Catalog
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/catalog/refresh", nil, &out)
}

// UsageQuery 是 /usage/* 的查询参数；零值的字段不带。
type UsageQuery struct {
	From, To string // RFC 3339 或 YYYY-MM-DD
	By       []string
	TZ       string
	Cursor   string
	Limit    int
}

func (q UsageQuery) values() url.Values {
	v := url.Values{}
	if q.From != "" {
		v.Set("from", q.From)
	}
	if q.To != "" {
		v.Set("to", q.To)
	}
	if len(q.By) > 0 {
		v.Set("by", strings.Join(q.By, ","))
	}
	if q.TZ != "" {
		v.Set("tz", q.TZ)
	}
	if q.Cursor != "" {
		v.Set("cursor", q.Cursor)
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	return v
}

// UsageSummary 汇总用量。Daemon 刚启动、聚合还没建好时返回 usage_indexing。
func (c *Client) UsageSummary(ctx context.Context, q UsageQuery) (api.UsageSummary, error) {
	var out api.UsageSummary
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/usage/summary?"+q.values().Encode(), nil, &out)
}

// UsageRecords 读用量明细，新的在前。
func (c *Client) UsageRecords(ctx context.Context, q UsageQuery) (api.UsageRecords, error) {
	var out api.UsageRecords
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/usage/records?"+q.values().Encode(), nil, &out)
}

// Routes 读最近的路由 trace，新的在前。
func (c *Client) Routes(ctx context.Context, limit int) ([]api.RouteTrace, error) {
	var out []api.RouteTrace
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/routes?limit="+strconv.Itoa(limit), nil, &out)
}

// Rests 读各 key 的冷却。
func (c *Client) Rests(ctx context.Context) ([]api.Rest, error) {
	var out []api.Rest
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/rests", nil, &out)
}

// RemoveRest 立即结束一个 key 的冷却；key 是 Rest.Key（<provider>/<key id>）。
func (c *Client) RemoveRest(ctx context.Context, key string) error {
	return c.do(ctx, http.MethodDelete, api.Prefix+"/rests/"+key, nil, nil)
}

// Concurrency 读进行中和排队的请求数。
func (c *Client) Concurrency(ctx context.Context) (api.Concurrency, error) {
	var out api.Concurrency
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/concurrency", nil, &out)
}

// Plugins 列出编进来的插件。
func (c *Client) Plugins(ctx context.Context) ([]api.Plugin, error) {
	var out []api.Plugin
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/plugins", nil, &out)
}

// Plugin 读一个插件。
func (c *Client) Plugin(ctx context.Context, id string) (api.Plugin, error) {
	var out api.Plugin
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/plugins/"+url.PathEscape(id), nil, &out)
}

// UpdatePlugin 确认插件（带上要确认的模块和版本）或打开 / 关掉它。
func (c *Client) UpdatePlugin(ctx context.Context, id string, u api.PluginUpdate) (api.Plugin, error) {
	var out api.Plugin
	return out, c.do(ctx, http.MethodPut, api.Prefix+"/plugins/"+url.PathEscape(id), u, &out)
}

// Accounts 列出订阅账号。
func (c *Client) Accounts(ctx context.Context) ([]api.Account, error) {
	var out []api.Account
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/accounts", nil, &out)
}

// Account 读一个订阅账号。
func (c *Client) Account(ctx context.Context, id string) (api.Account, error) {
	var out api.Account
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/accounts/"+url.PathEscape(id), nil, &out)
}

// Authorize 发起新授权；req.Account 是要重新授权的账号。返回的 URL 一定是 https://。
func (c *Client) Authorize(ctx context.Context, req api.AuthorizeRequest) (api.AuthStart, error) {
	var out api.AuthStart
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/accounts/authorize", req, &out)
}

// PasteAuth 提交 paste 方式里用户粘贴的回调地址或授权码。
func (c *Client) PasteAuth(ctx context.Context, authID, input string) (api.AuthResult, error) {
	var out api.AuthResult
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/accounts/authorize/"+url.PathEscape(authID)+"/paste", api.AuthPaste{Input: input}, &out)
}

// CancelAuth 取消一次授权。
func (c *Client) CancelAuth(ctx context.Context, authID string) error {
	return c.do(ctx, http.MethodDelete, api.Prefix+"/accounts/authorize/"+url.PathEscape(authID), nil, nil)
}

// SetAccountSettings 保存账号设置；s.Revision 必须是读到的值。
func (c *Client) SetAccountSettings(ctx context.Context, id string, s api.AccountSettings) (api.Account, error) {
	var out api.Account
	return out, c.do(ctx, http.MethodPut, api.Prefix+"/accounts/"+url.PathEscape(id)+"/settings", s, &out)
}

// DeleteAccount 删除订阅账号。
func (c *Client) DeleteAccount(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, api.Prefix+"/accounts/"+url.PathEscape(id), nil, nil)
}

// Groups 列出路由组，包括只读的自动发现组（Auto 为 true）。
func (c *Client) Groups(ctx context.Context) ([]api.Group, error) {
	var out []api.Group
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/groups", nil, &out)
}

// Group 读一个路由组。
func (c *Client) Group(ctx context.Context, id string) (api.Group, error) {
	var out api.Group
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/groups/"+url.PathEscape(id), nil, &out)
}

// CreateGroup 新建路由组。
func (c *Client) CreateGroup(ctx context.Context, spec api.GroupSpec) (api.Group, error) {
	var out api.Group
	return out, c.do(ctx, http.MethodPost, api.Prefix+"/groups", spec, &out)
}

// UpdateGroup 修改路由组；spec.Revision 必须是读到的值。spec.ID 不同时改名。
func (c *Client) UpdateGroup(ctx context.Context, id string, spec api.GroupSpec) (api.Group, error) {
	var out api.Group
	return out, c.do(ctx, http.MethodPut, api.Prefix+"/groups/"+url.PathEscape(id), spec, &out)
}

// DeleteGroup 删除路由组；被别的组引用时返回 in_use。
func (c *Client) DeleteGroup(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, api.Prefix+"/groups/"+url.PathEscape(id), nil, nil)
}

// Settings 读实例级设置。
func (c *Client) Settings(ctx context.Context) (api.Settings, error) {
	var out api.Settings
	return out, c.do(ctx, http.MethodGet, api.Prefix+"/settings", nil, &out)
}

// UpdateSettings 整体替换实例级设置；s.Revision 必须是读到的值。
func (c *Client) UpdateSettings(ctx context.Context, s api.Settings) (api.Settings, error) {
	var out api.Settings
	return out, c.do(ctx, http.MethodPut, api.Prefix+"/settings", s, &out)
}
