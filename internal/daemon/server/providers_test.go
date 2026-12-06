package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// fakeVendor 是 OpenAI 形状的假厂商，列出 deepseek-v4-pro（兜底快照里有它的元数据）和一个目录里没有的模型。
func fakeVendor(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-vendor-12345678" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":"bad key"}`))
			return
		}
		w.Write([]byte(`{"data":[{"id":"deepseek-v4-pro"},{"id":"house-model-x"}]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// W4 + W8：用管理 API 添加 provider，自动拉到模型列表；不联网时模型目录用兜底快照，
// /models 带元数据；修改时不带 secret 的 key 保留原值；并发修改返回 revision_conflict。
func TestProvidersThroughAdminAPI(t *testing.T) {
	vendor := fakeVendor(t)
	d := start(t, nil, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()

	presets, err := c.Presets(ctx)
	if err != nil || len(presets) != 13 {
		t.Fatalf("%d presets, %v", len(presets), err)
	}
	cat, err := c.Catalog(ctx)
	if err != nil || cat.Source != "bundled" || cat.Models == 0 {
		t.Fatalf("catalog %+v %v", cat, err)
	}

	events, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()

	p, err := c.CreateProvider(ctx, api.ProviderSpec{
		ID: "ds", Preset: "custom", Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"},
		Keys: []api.ProviderKeySpec{{Name: "main", Secret: "sk-vendor-12345678"}}, PriceRate: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Models) != 2 || p.ModelsError != "" || p.Keys[0].Last4 != "5678" || p.Revision != 1 {
		t.Fatalf("%+v", p)
	}
	if ev := next(t, events); ev.Type != api.EventConfigChanged || !strings.Contains(string(ev.Data), "providers") {
		t.Fatalf("%+v", ev)
	}

	ms, err := c.Models(ctx)
	if err != nil || len(ms) != 2 {
		t.Fatalf("%+v %v", ms, err)
	}
	known := ms[0]
	if known.ID != "ds/deepseek-v4-pro" || !known.Known || known.Context == 0 || known.Price == nil || known.Upstream != "deepseek-v4-pro" {
		t.Fatalf("%+v", known)
	}
	if unknown := ms[1]; unknown.Known || unknown.ID != "ds/house-model-x" {
		t.Fatalf("%+v", unknown)
	}

	// 修改：key 不带 secret 保留原值，禁用一个模型
	spec := api.ProviderSpec{ID: "ds", Preset: "custom", Endpoints: p.Endpoints, Revision: p.Revision,
		Keys:   []api.ProviderKeySpec{{ID: p.Keys[0].ID}},
		Models: []api.ProviderModel{{ID: "house-model-x", Disabled: true}}}
	p2, err := c.UpdateProvider(ctx, "ds", spec)
	if err != nil || p2.Revision != 2 || p2.Keys[0].Last4 != "5678" {
		t.Fatalf("%+v %v", p2, err)
	}
	if ms, _ := c.Models(ctx); len(ms) != 1 {
		t.Fatalf("disabled model still listed: %+v", ms)
	}
	// 另一台设备拿着旧 revision 修改
	if _, err := c.UpdateProvider(ctx, "ds", spec); !client.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "group", Endpoints: api.Endpoints{Chat: vendor.URL}}); !client.IsCode(err, api.CodeIDConflict) {
		t.Fatalf("reserved id: %v", err)
	}
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "x"}); !client.IsCode(err, api.CodeInvalidArgument) {
		t.Fatalf("no endpoint: %v", err)
	}

	// 测试连接
	res, err := c.TestProvider(ctx, "ds", "")
	if err != nil || len(res.Results) != 1 || !res.Results[0].OK {
		t.Fatalf("%+v %v", res, err)
	}

	// 重启后 key 还能用（加密存储、能解密）
	raw, _ := os.ReadFile(filepath.Join(d.cfg.DataDir, "providers.json"))
	if strings.Contains(string(raw), "sk-vendor") {
		t.Fatal("providers.json holds the key in plaintext")
	}
	dataDir := d.cfg.DataDir
	d.stop(t)
	d2 := start(t, func(cfg *config.Config) {
		cfg.DataDir = dataDir
		cfg.ControlSocket = filepath.Join(dataDir, "birdied.sock")
	}, Options{})
	c2, _ := d2.addHeader(t, "laptop2")
	if res, err := c2.TestProvider(ctx, "ds", ""); err != nil || !res.Results[0].OK {
		t.Fatalf("after restart: %+v %v", res, err)
	}
	if err := c2.DeleteProvider(ctx, "ds"); err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Provider(ctx, "ds"); !client.IsCode(err, api.CodeNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	b, _ := json.Marshal(res)
	if strings.Contains(string(b), "sk-vendor") {
		t.Fatal("test result leaks the key")
	}
}

// 模型目录从配置的地址更新（这里是假的 models.dev），之后 /models 用新元数据。
func TestCatalogRefreshFromConfiguredURL(t *testing.T) {
	md := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		top := map[string]any{}
		for i := 0; i < 6; i++ {
			top["p"+string(rune('a'+i))] = map[string]any{"models": map[string]any{"m": map[string]any{"id": "m"}}}
		}
		top["acme"] = map[string]any{"models": map[string]any{"house-model-x": map[string]any{
			"id": "house-model-x", "name": "House X", "limit": map[string]any{"context": 32000, "output": 4000}}}}
		json.NewEncoder(w).Encode(top)
	}))
	defer md.Close()
	vendor := fakeVendor(t)
	d := start(t, func(cfg *config.Config) { cfg.CatalogURL = md.URL }, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()
	st, err := c.RefreshCatalog(ctx)
	if err != nil || st.Source != "models.dev" || st.Providers != 7 {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "ds", Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"},
		Keys: []api.ProviderKeySpec{{Secret: "sk-vendor-12345678"}}}); err != nil {
		t.Fatal(err)
	}
	ms, _ := c.Models(ctx)
	var house api.Model
	for _, m := range ms {
		if m.Upstream == "house-model-x" {
			house = m
		}
	}
	if !house.Known || house.Name != "House X" || house.Context != 32000 {
		t.Fatalf("%+v", house)
	}
	if _, err := os.Stat(filepath.Join(d.cfg.DataDir, "cache", "catalog", "models-dev.json")); err != nil {
		t.Fatalf("no cache written: %v", err)
	}
}
