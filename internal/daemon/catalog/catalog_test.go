package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// fixture 是 models.dev api.json 的一小份，形状照真实数据。
func fixture(providers int) []byte {
	top := map[string]any{
		"anthropic": map[string]any{"id": "anthropic", "models": map[string]any{
			"claude-test-1": map[string]any{
				"id": "claude-test-1", "name": "Claude Test 1", "reasoning": true, "tool_call": true, "attachment": true,
				"temperature": false, "release_date": "2026-09-28",
				"reasoning_options": []any{map[string]any{"type": "effort", "values": []any{"low", "high"}}, map[string]any{"type": "toggle"}},
				"modalities":        map[string]any{"input": []any{"text", "image"}, "output": []any{"text"}},
				"limit":             map[string]any{"context": 1000000, "output": 128000},
				"cost":              map[string]any{"input": 2, "output": 10, "cache_read": 0.1, "cache_write": 2.5},
			},
		}},
		"openrouter": map[string]any{"id": "openrouter", "models": map[string]any{
			"anthropic/claude-test-1": map[string]any{"id": "anthropic/claude-test-1", "limit": map[string]any{"context": 200000, "input": 180000}},
		}},
		"broken": "not an object",
	}
	for i := 0; i < providers; i++ {
		top[fmt.Sprintf("p%d", i)] = map[string]any{"models": map[string]any{"m": map[string]any{"id": "m"}}}
	}
	b, _ := json.Marshal(top)
	return b
}

func TestParse(t *testing.T) {
	d, err := Parse(fixture(0))
	if err != nil {
		t.Fatal(err)
	}
	m := d.Providers["anthropic"]["claude-test-1"]
	if !m.Reasoning || !m.ToolCall || m.Context != 1000000 || m.MaxOutput != 128000 || m.Price == nil || m.Price.CacheRead != 0.1 ||
		len(m.Efforts) != 2 || !m.Images() || m.Temperature == nil || *m.Temperature {
		t.Fatalf("%+v", m)
	}
	if or := d.Providers["openrouter"]["anthropic/claude-test-1"]; or.Context != 180000 {
		t.Fatalf("limit.input not preferred: %+v", or)
	}
	if _, ok := d.Providers["broken"]; ok {
		t.Fatal("broken provider kept")
	}
}

func TestBundledSnapshot(t *testing.T) {
	c := New(Options{URL: Off})
	s := c.Status()
	if s.Source != SourceBundled || s.Providers < 10 || s.Models < 100 {
		t.Fatalf("%+v", s)
	}
	for _, pid := range []string{"anthropic", "openai", "deepseek"} {
		if len(c.data.Providers[pid]) == 0 {
			t.Errorf("bundled snapshot has no %s models", pid)
		}
	}
}

func TestLookupOrder(t *testing.T) {
	d, _ := Parse(fixture(0))
	c := New(Options{URL: Off})
	c.set(d, SourceLive)
	if m, pid, ok := c.Lookup("claude-test-1", nil); !ok || pid != "anthropic" || m.Context != 1000000 {
		t.Fatalf("%s %+v", pid, m)
	}
	if _, pid, ok := c.Lookup("anthropic/claude-test-1", []string{"openrouter"}); !ok || pid != "openrouter" {
		t.Fatalf("preferred provider: %s", pid)
	}
	// 去掉 vendor 前缀再找
	if _, pid, ok := c.Lookup("someone/claude-test-1", nil); !ok || pid != "anthropic" {
		t.Fatalf("prefix stripped: %s %v", pid, ok)
	}
	if _, _, ok := c.Lookup("CLAUDE-TEST-1", nil); !ok {
		t.Fatal("case-insensitive lookup")
	}
	if _, _, ok := c.Lookup("nope", nil); ok {
		t.Fatal("unknown model found")
	}
}

func TestRefreshAndCache(t *testing.T) {
	var hits, notModified atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("If-None-Match") == `"v1"` {
			notModified.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Write(fixture(10))
	}))
	defer srv.Close()
	cache := t.TempDir()
	c := New(Options{URL: srv.URL, CacheDir: cache})
	if err := c.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s := c.Status(); s.Source != SourceLive || s.Providers != 12 {
		t.Fatalf("%+v", s)
	}
	// 重启：从缓存读，不联网
	c2 := New(Options{URL: Off, CacheDir: cache})
	if s := c2.Status(); s.Source != SourceCache || s.Providers != 12 {
		t.Fatalf("from cache: %+v", s)
	}
	// 带 ETag 再拉：304
	c3 := New(Options{URL: srv.URL, CacheDir: cache})
	if err := c3.Refresh(context.Background()); err != nil || notModified.Load() != 1 {
		t.Fatalf("304: %v (%d)", err, notModified.Load())
	}
	if s := c3.Status(); s.Providers != 12 {
		t.Fatalf("after 304: %+v", s)
	}
}

// 下载失败或内容可疑时保留原来的目录。
func TestRefreshFailureKeepsCatalog(t *testing.T) {
	for name, h := range map[string]http.HandlerFunc{
		"500":   func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) },
		"tiny":  func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"a":{"models":{"m":{}}}}`)) },
		"html":  func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>blocked</html>")) },
		"empty": func(w http.ResponseWriter, r *http.Request) {},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(h)
			defer srv.Close()
			c := New(Options{URL: srv.URL, CacheDir: t.TempDir()})
			before := c.Status()
			if err := c.Refresh(context.Background()); err == nil {
				t.Fatal("no error")
			}
			if after := c.Status(); after.Models != before.Models || after.Source != SourceBundled || after.LastError == "" {
				t.Fatalf("%+v → %+v", before, after)
			}
		})
	}
}

func TestStalledDownload(t *testing.T) {
	old := stallAfter
	stallAfter = 200 * time.Millisecond
	defer func() { stallAfter = old }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("{"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	c := New(Options{URL: srv.URL})
	start := time.Now()
	err := c.Refresh(context.Background())
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err %v after %v", err, time.Since(start))
	}
}

func TestCorruptCacheFallsBack(t *testing.T) {
	cache := t.TempDir()
	p := filepath.Join(cache, "catalog", "models-dev.json")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, make([]byte, 100), 0o600)
	if s := New(Options{URL: Off, CacheDir: cache}).Status(); s.Source != SourceBundled {
		t.Fatalf("%+v", s)
	}
}

func TestRunOffReturns(t *testing.T) {
	done := make(chan struct{})
	go func() { New(Options{URL: Off}).Run(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run with URL off didn't return")
	}
}
