package catalog

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"slices"
)

// rawProvider、rawModel 是 models.dev api.json 里用到的字段。
type rawProvider struct {
	ID     string              `json:"id"`
	Models map[string]rawModel `json:"models"`
}

type rawModel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Family      string `json:"family"`
	Attachment  bool   `json:"attachment"`
	Reasoning   bool   `json:"reasoning"`
	ToolCall    bool   `json:"tool_call"`
	Temperature *bool  `json:"temperature"`
	ReleaseDate string `json:"release_date"`
	Options     []struct {
		Type   string `json:"type"`
		Values []any  `json:"values"`
	} `json:"reasoning_options"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Input   int `json:"input"`
		Output  int `json:"output"`
	} `json:"limit"`
	Cost *struct {
		Input      float64 `json:"input"`
		Output     float64 `json:"output"`
		CacheRead  float64 `json:"cache_read"`
		CacheWrite float64 `json:"cache_write"`
	} `json:"cost"`
}

// Parse 把 models.dev 的 api.json 转成精简格式。单个 provider 或模型的字段解析不了时
// 跳过它，不让一条坏数据拖垮整个目录。
func Parse(raw []byte) (*Data, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("models.dev catalog: %w", err)
	}
	d := &Data{Version: 1, Providers: map[string]map[string]Model{}}
	for pid, msg := range top {
		var p rawProvider
		if json.Unmarshal(msg, &p) != nil || len(p.Models) == 0 {
			continue
		}
		models := make(map[string]Model, len(p.Models))
		for mid, rm := range p.Models {
			if rm.ID == "" {
				rm.ID = mid
			}
			models[mid] = convert(rm)
		}
		d.Providers[pid] = models
	}
	return d, nil
}

func convert(rm rawModel) Model {
	m := Model{
		ID: rm.ID, Name: rm.Name, Family: rm.Family, Reasoning: rm.Reasoning, ToolCall: rm.ToolCall,
		Attachment: rm.Attachment, Temperature: rm.Temperature, Input: rm.Modalities.Input, Output: rm.Modalities.Output,
		Context: rm.Limit.Input, MaxOutput: rm.Limit.Output, Released: rm.ReleaseDate,
	}
	if m.Context == 0 {
		m.Context = rm.Limit.Context
	}
	if m.Name == m.ID {
		m.Name = ""
	}
	for _, o := range rm.Options {
		if o.Type != "effort" {
			continue
		}
		for _, v := range o.Values {
			if s, ok := v.(string); ok && !slices.Contains(m.Efforts, s) {
				m.Efforts = append(m.Efforts, s)
			}
		}
	}
	if c := rm.Cost; c != nil && (c.Input > 0 || c.Output > 0 || c.CacheRead > 0 || c.CacheWrite > 0) {
		m.Price = &Price{Input: c.Input, Output: c.Output, CacheRead: c.CacheRead, CacheWrite: c.CacheWrite}
	}
	return m
}

// Filter 只留 keep 里的 provider（生成兜底快照用）。
func (d *Data) Filter(keep []string) *Data {
	out := &Data{Version: d.Version, FetchedAt: d.FetchedAt, Providers: map[string]map[string]Model{}}
	for _, pid := range keep {
		if ms, ok := d.Providers[pid]; ok {
			out.Providers[pid] = ms
		}
	}
	return out
}

// EncodeGzip 把目录编码成 gzip 压缩的 JSON（兜底快照的格式）。
func (d *Data) EncodeGzip() ([]byte, error) {
	var b bytes.Buffer
	zw, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if err := json.NewEncoder(zw).Encode(d); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// BundledProviders 是兜底快照里保留的 models.dev provider：预设对应的几家，加上常见的厂商。
var BundledProviders = []string{
	"anthropic", "openai", "google", "deepseek", "moonshotai", "moonshotai-cn", "zhipuai", "zhipuai-coding-plan",
	"minimax", "minimax-cn", "alibaba", "alibaba-cn", "volcengine", "volcengine-coding-plan", "openrouter",
	"xai", "mistral", "lmstudio", "ollama-cloud",
}
