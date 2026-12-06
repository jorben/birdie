// Package catalog 是模型目录（docs/m1/01-plan.md §6.3）：上下文窗口、价格、推理档位、模态
// 等元数据，来自 models.dev。
//
// 启动时读缓存（<cache-dir>/catalog/models-dev.json）；没有缓存或读不出时用编进二进制的
// 兜底快照（bundled.json.gz，只含预设用到的几家）。后台每天从 models.dev 更新一次，下载走
// stall 停滞检测。缓存可以丢，读不出时当作没有（和 state/ 一样，是唯一允许“当作空”的一类）。
package catalog

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/x/stall"
	"github.com/jorben/birdie/internal/x/steady"
)

// DefaultURL 是 models.dev 的目录地址。
const DefaultURL = "https://models.dev/api.json"

// Off 作为 URL 时不联网更新（只用缓存和兜底快照）。
const Off = "off"

// 更新节奏和限制。
var (
	refreshEvery = 24 * time.Hour
	checkEvery   = time.Hour
	stallAfter   = 30 * time.Second
	maxDownload  = int64(64 << 20)
)

// Price 是每百万 token 的美元价格。
type Price struct {
	Input      float64 `json:"in"`
	Output     float64 `json:"out"`
	CacheRead  float64 `json:"cr,omitempty"`
	CacheWrite float64 `json:"cw,omitempty"`
}

// Model 是一个模型的元数据。
type Model struct {
	ID          string   `json:"id"`
	Name        string   `json:"n,omitempty"`
	Family      string   `json:"f,omitempty"`
	Reasoning   bool     `json:"r,omitempty"`
	Efforts     []string `json:"e,omitempty"` // 推理档位，如 low / medium / high
	ToolCall    bool     `json:"t,omitempty"`
	Attachment  bool     `json:"a,omitempty"`
	Temperature *bool    `json:"temp,omitempty"` // false：不接受 temperature
	Input       []string `json:"mi,omitempty"`   // 输入模态：text、image、pdf、audio、video
	Output      []string `json:"mo,omitempty"`
	Context     int      `json:"ctx,omitempty"` // 输入上限（models.dev 的 limit.input，没有时用 limit.context）
	MaxOutput   int      `json:"out,omitempty"`
	Price       *Price   `json:"p,omitempty"`
	Released    string   `json:"d,omitempty"` // YYYY-MM-DD
}

// Images 报告模型是否接受图片输入。
func (m Model) Images() bool { return slices.Contains(m.Input, "image") }

// Data 是精简后的目录：provider id → 模型 id → 元数据。缓存和兜底快照都用这个格式。
type Data struct {
	Version   int                         `json:"version"`
	FetchedAt time.Time                   `json:"fetchedAt"`
	ETag      string                      `json:"etag,omitempty"`
	Providers map[string]map[string]Model `json:"providers"`
}

// 来源。
const (
	SourceBundled = "bundled"
	SourceCache   = "cache"
	SourceLive    = "models.dev"
)

//go:generate go run ./gen -out bundled.json.gz
//go:embed bundled.json.gz
var bundled []byte

// firstParty 是按模型 id 查找、没有指定 provider 时优先的几家（厂商自己的元数据最准）。
var firstParty = []string{"anthropic", "openai", "google", "deepseek", "moonshotai", "zhipuai", "minimax", "alibaba", "xai", "mistral", "volcengine"}

// Catalog 是模型目录。并发安全。
type Catalog struct {
	url, cacheFile string
	log            *slog.Logger
	hc             *http.Client

	mu     sync.RWMutex
	data   *Data
	index  map[string][]string // 模型 id（小写）→ 提供它的 provider id，按 id 排序
	source string
	err    error // 最近一次更新失败的原因
}

// Options 配置 Catalog。
type Options struct {
	URL      string       // models.dev 地址；Off 表示不联网
	CacheDir string       // 缓存目录；空表示不缓存
	Client   *http.Client // 出站客户端
	Log      *slog.Logger
}

// New 建一个目录：读缓存，没有时用兜底快照。不联网，联网更新在 Run 里。
func New(o Options) *Catalog {
	c := &Catalog{url: o.URL, log: o.Log, hc: o.Client}
	if c.url == "" {
		c.url = DefaultURL
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	if c.hc == nil {
		c.hc = http.DefaultClient
	}
	if o.CacheDir != "" {
		c.cacheFile = filepath.Join(o.CacheDir, "catalog", "models-dev.json")
		if d, err := readCache(c.cacheFile); err == nil {
			c.set(d, SourceCache)
			return c
		} else if !errors.Is(err, os.ErrNotExist) {
			c.log.Warn("model catalog cache unreadable; using the bundled snapshot", "path", c.cacheFile, "err", err)
		}
	}
	d, err := decodeGzip(bundled)
	if err != nil {
		// 编进去的快照坏了是构建问题，测试会抓到；运行时退化成空目录
		c.log.Error("bundled model catalog unreadable", "err", err)
		d = &Data{Version: 1, Providers: map[string]map[string]Model{}}
	}
	c.set(d, SourceBundled)
	return c
}

func (c *Catalog) set(d *Data, source string) {
	idx := map[string][]string{}
	for pid, models := range d.Providers {
		for mid := range models {
			k := strings.ToLower(mid)
			idx[k] = append(idx[k], pid)
		}
	}
	for _, v := range idx {
		sort.Strings(v)
	}
	c.mu.Lock()
	c.data, c.index, c.source = d, idx, source
	c.mu.Unlock()
}

// Status 是目录的来源和规模。
type Status struct {
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetchedAt,omitzero"`
	Providers int       `json:"providers"`
	Models    int       `json:"models"`
	LastError string    `json:"lastError,omitempty"`
}

// Status 返回当前状态。
func (c *Catalog) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := Status{Source: c.source, FetchedAt: c.data.FetchedAt, Providers: len(c.data.Providers), Models: len(c.index)}
	if c.err != nil {
		s.LastError = c.err.Error()
	}
	return s
}

// Lookup 找模型 id 的元数据。prefer 是优先查找的 models.dev provider（来自预设）；
// 之后查几家厂商自己，再查任意一家；带 vendor/ 前缀的 id 找不到时去掉前缀再找一遍。
func (c *Catalog) Lookup(model string, prefer []string) (Model, string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if m, pid, ok := c.lookup(model, prefer); ok {
		return m, pid, true
	}
	if i := strings.LastIndex(model, "/"); i >= 0 && i < len(model)-1 {
		return c.lookup(model[i+1:], prefer)
	}
	return Model{}, "", false
}

func (c *Catalog) lookup(model string, prefer []string) (Model, string, bool) {
	get := func(pid string) (Model, bool) {
		ms := c.data.Providers[pid]
		if m, ok := ms[model]; ok {
			return m, true
		}
		for id, m := range ms { // 大小写不同（厂商列表里的 id 和 models.dev 的写法不一致）
			if strings.EqualFold(id, model) {
				return m, true
			}
		}
		return Model{}, false
	}
	pids := c.index[strings.ToLower(model)]
	if len(pids) == 0 {
		return Model{}, "", false
	}
	for _, list := range [][]string{prefer, firstParty, pids} {
		for _, pid := range list {
			if m, ok := get(pid); ok {
				return m, pid, true
			}
		}
	}
	return Model{}, "", false
}

// Run 在后台更新目录，直到 ctx 结束：缓存超过一天（或没有）时立即更新，之后每小时检查一次。
// URL 是 Off 时直接返回。
func (c *Catalog) Run(ctx context.Context) {
	if c.url == Off {
		return
	}
	for {
		c.mu.RLock()
		age := time.Since(c.data.FetchedAt)
		live := c.source != SourceBundled
		c.mu.RUnlock()
		if !live || age >= refreshEvery {
			if err := c.Refresh(ctx); err != nil && ctx.Err() == nil {
				c.log.Warn("model catalog update failed; will retry", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(checkEvery):
		}
	}
}

// Refresh 从 models.dev 下载一次（带 If-None-Match），成功后写缓存并替换内存里的目录。
func (c *Catalog) Refresh(ctx context.Context) error {
	err := c.refresh(ctx)
	c.mu.Lock()
	c.err = err
	c.mu.Unlock()
	return err
}

func (c *Catalog) refresh(ctx context.Context) error {
	if c.url == Off {
		return errors.New("model catalog updates are off")
	}
	ctx, watch := stall.Start(ctx, stallAfter)
	defer watch.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	c.mu.RLock()
	etag, source := c.data.ETag, c.source
	c.mu.RUnlock()
	if etag != "" && source != SourceBundled {
		req.Header.Set("If-None-Match", etag)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return watch.Err(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		c.mu.Lock()
		d := *c.data
		d.FetchedAt = time.Now().UTC()
		c.mu.Unlock()
		c.set(&d, SourceLive)
		c.writeCache(&d)
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", c.url, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(watch.Reader(resp.Body), maxDownload+1))
	if err != nil {
		return watch.Err(err)
	}
	if int64(len(raw)) > maxDownload {
		return fmt.Errorf("%s: larger than %d bytes", c.url, maxDownload)
	}
	d, err := Parse(raw)
	if err != nil {
		return err
	}
	if len(d.Providers) < 5 {
		return fmt.Errorf("%s: only %d providers; refusing to replace the catalog", c.url, len(d.Providers))
	}
	d.FetchedAt = time.Now().UTC()
	d.ETag = resp.Header.Get("ETag")
	c.set(d, SourceLive)
	c.writeCache(d)
	c.log.Info("model catalog updated", "providers", len(d.Providers))
	return nil
}

func (c *Catalog) writeCache(d *Data) {
	if c.cacheFile == "" {
		return
	}
	b, err := json.Marshal(d)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(c.cacheFile), 0o700)
	}
	if err == nil {
		err = steady.WriteFile(c.cacheFile, b, 0o600)
	}
	if err != nil {
		c.log.Warn("model catalog cache not written", "err", err)
	}
}

func readCache(path string) (*Data, error) {
	b, err := steady.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var d Data
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	if d.Version != 1 || len(d.Providers) == 0 {
		return nil, fmt.Errorf("unexpected cache contents (version %d, %d providers)", d.Version, len(d.Providers))
	}
	return &d, nil
}

func decodeGzip(b []byte) (*Data, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	var d Data
	if err := json.NewDecoder(zr).Decode(&d); err != nil {
		return nil, err
	}
	return &d, nil
}
