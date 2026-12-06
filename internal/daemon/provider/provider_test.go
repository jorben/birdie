package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

var quiet = slog.New(slog.DiscardHandler)

func sealer(t *testing.T, b byte) *store.Sealer {
	t.Helper()
	s, err := store.NewSealer(bytes.Repeat([]byte{b}, store.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Load(filepath.Join(dir, File), sealer(t, 1), quiet)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// vendor 是假的厂商：OpenAI 形状的 /v1/models，记下收到的 key。
type vendor struct {
	*httptest.Server
	hits    atomic.Int32
	lastKey atomic.Value
	models  []string
	status  int
}

func newVendor(t *testing.T, models ...string) *vendor {
	v := &vendor{models: models, status: 200}
	v.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v.hits.Add(1)
		v.lastKey.Store(r.Header.Get("Authorization"))
		if v.status != 200 {
			w.WriteHeader(v.status)
			w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			var data []map[string]string
			for _, m := range v.models {
				data = append(data, map[string]string{"id": m, "object": "model"})
			}
			json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": data})
		case "/v1/chat/completions":
			w.Write([]byte(`{"choices":[{"message":{"content":"h"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(v.Close)
	return v
}

func boolp(b bool) *bool { return &b }

func customSpec(id, base string, keys ...string) api.ProviderSpec {
	s := api.ProviderSpec{ID: id, Preset: "custom", Endpoints: api.Endpoints{Chat: base + "/v1"}}
	for _, k := range keys {
		s.Keys = append(s.Keys, api.ProviderKeySpec{Secret: k})
	}
	return s
}

func TestCreateFetchesModels(t *testing.T) {
	v := newVendor(t, "deepseek-v4-pro", "deepseek-v4-flash", "text-embedding-3")
	s := newStore(t, t.TempDir())
	p, err := s.Create(context.Background(), customSpec("deepseek", v.URL, "sk-test-abcdefgh"))
	if err != nil {
		t.Fatal(err)
	}
	if got := p.EnabledModels(); len(got) != 2 || got[0] != "deepseek-v4-pro" {
		t.Fatalf("models %v (embedding should be filtered)", got)
	}
	if v.lastKey.Load() != "Bearer sk-test-abcdefgh" || p.ModelsError != "" || p.ModelsRefreshedAt.IsZero() {
		t.Fatalf("key %v, err %q", v.lastKey.Load(), p.ModelsError)
	}
	view := p.View()
	if view.Keys[0].Last4 != "efgh" || view.Revision != 1 || view.Name != "deepseek" || !view.Enabled || view.Routing != "order" || view.PriceRate != 1 {
		t.Fatalf("%+v", view)
	}
	b, _ := json.Marshal(view)
	if bytes.Contains(b, []byte("sk-test")) {
		t.Fatal("view leaks the key")
	}
}

func TestCreateWithFailingVendorStillCreates(t *testing.T) {
	v := newVendor(t)
	v.status = 401
	s := newStore(t, t.TempDir())
	p, err := s.Create(context.Background(), customSpec("x", v.URL, "sk-bad-12345678"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.ModelsError, "401") || !strings.Contains(p.ModelsError, "invalid api key") {
		t.Fatalf("modelsError %q", p.ModelsError)
	}
}

func TestKeysAreEncryptedAndPreserved(t *testing.T) {
	v := newVendor(t, "m1")
	dir := t.TempDir()
	s := newStore(t, dir)
	p, _ := s.Create(context.Background(), customSpec("p", v.URL, "sk-first-11111111", "sk-second-22222222"))
	raw, _ := os.ReadFile(filepath.Join(dir, File))
	if bytes.Contains(raw, []byte("sk-first")) || !bytes.Contains(raw, []byte("enc:v1:")) {
		t.Fatalf("providers.json holds plaintext: %s", raw)
	}
	k1, k2 := p.Keys[0], p.Keys[1]
	// PUT：k1 不带 secret（保留），k2 不出现（删除），新增 k3
	spec := customSpec("p", v.URL)
	spec.Revision = p.Revision
	spec.Keys = []api.ProviderKeySpec{{ID: k1.ID, Name: "renamed", Enabled: boolp(false)}, {Secret: "sk-third-33333333"}}
	p2, err := s.Update(context.Background(), "p", spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Keys) != 2 || p2.Keys[0].ID != k1.ID || p2.Keys[0].Secret() != "sk-first-11111111" || p2.Keys[0].Name != "renamed" || p2.Keys[0].Enabled {
		t.Fatalf("%+v", p2.Keys)
	}
	if p2.Keys[1].Secret() != "sk-third-33333333" || p2.Keys[1].ID == k2.ID {
		t.Fatalf("new key %+v", p2.Keys[1])
	}
	// 重新加载后仍能解密
	s2 := newStore(t, dir)
	p3, _ := s2.Get("p")
	if p3.Keys[0].Secret() != "sk-first-11111111" {
		t.Fatal("key lost after reload")
	}
	// 不存在的 key id、没有 secret 的新 key
	bad := customSpec("p", v.URL)
	bad.Revision = p3.Revision
	bad.Keys = []api.ProviderKeySpec{{ID: "pk_nope"}}
	if _, err := s2.Update(context.Background(), "p", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown key id: %v", err)
	}
	bad.Keys = []api.ProviderKeySpec{{Name: "no secret"}}
	if _, err := s2.Update(context.Background(), "p", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("new key without secret: %v", err)
	}
}

// secret.key 换了（例如恢复备份时漏了它）：照常加载，key 标为 undecryptable，原密文保留；
// 重新填写后恢复。
func TestUndecryptableKeys(t *testing.T) {
	v := newVendor(t, "m1")
	dir := t.TempDir()
	s := newStore(t, dir)
	p, _ := s.Create(context.Background(), customSpec("p", v.URL, "sk-old-12345678"))
	other, err := Load(filepath.Join(dir, File), sealer(t, 2), quiet)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := other.Get("p")
	if !q.View().Keys[0].Undecryptable || len(q.UsableKeys()) != 0 {
		t.Fatalf("%+v", q.View().Keys)
	}
	if r, _ := other.Test(context.Background(), "p", ""); r.Results[0].OK || !strings.Contains(r.Results[0].Error, "decrypt") {
		t.Fatalf("%+v", r)
	}
	spec := customSpec("p", v.URL)
	spec.Revision = q.Revision
	spec.Keys = []api.ProviderKeySpec{{ID: p.Keys[0].ID, Secret: "sk-new-87654321"}}
	q2, err := other.Update(context.Background(), "p", spec)
	if err != nil || q2.View().Keys[0].Undecryptable || q2.Keys[0].Secret() != "sk-new-87654321" {
		t.Fatalf("%+v %v", q2.View().Keys, err)
	}
}

func TestRevisionConflictAndRename(t *testing.T) {
	v := newVendor(t, "m1")
	s := newStore(t, t.TempDir())
	p, _ := s.Create(context.Background(), customSpec("a", v.URL, "sk-aaaaaaaa"))
	s.Create(context.Background(), customSpec("b", v.URL, "sk-bbbbbbbb"))
	spec := customSpec("a", v.URL)
	spec.Keys = []api.ProviderKeySpec{{ID: p.Keys[0].ID}}
	spec.Revision = p.Revision + 5
	if _, err := s.Update(context.Background(), "a", spec); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	spec.Revision = p.Revision
	spec.ID = "b"
	if _, err := s.Update(context.Background(), "a", spec); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("rename onto another: %v", err)
	}
	spec.ID = "a2"
	p2, err := s.Update(context.Background(), "a", spec)
	if err != nil || p2.ID != "a2" || p2.Revision != 2 || p2.UID != p.UID {
		t.Fatalf("%+v %v", p2, err)
	}
	if _, ok := s.Get("a"); ok {
		t.Fatal("old id still there")
	}
	for _, id := range []string{"group", "auto", "Bad", "has space", strings.Repeat("x", 33)} {
		if _, err := s.Create(context.Background(), customSpec(id, v.URL, "sk-x")); err == nil {
			t.Errorf("id %q accepted", id)
		}
	}
	s.Reserved = func(id string) bool { return id == "codex" }
	if _, err := s.Create(context.Background(), customSpec("codex", v.URL, "sk-x")); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("plugin id: %v", err)
	}
}

func TestModelsMerge(t *testing.T) {
	v := newVendor(t, "m1", "m2")
	s := newStore(t, t.TempDir())
	p, _ := s.Create(context.Background(), customSpec("p", v.URL, "sk-12345678"))
	spec := customSpec("p", v.URL)
	spec.Revision = p.Revision
	spec.Keys = []api.ProviderKeySpec{{ID: p.Keys[0].ID}}
	spec.Models = []api.ProviderModel{{ID: "m2", Disabled: true}, {ID: "my-finetune"}}
	p, err := s.Update(context.Background(), "p", spec)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.EnabledModels(), ","); got != "m1,my-finetune" {
		t.Fatalf("enabled %s", got)
	}
	// 厂商列表变了：m1 下架、m3 上架；m2 仍是禁用，手动添加的保留
	v.models = []string{"m2", "m3"}
	p, _ = s.RefreshModels(context.Background(), "p")
	if got := strings.Join(p.EnabledModels(), ","); got != "m3,my-finetune" {
		t.Fatalf("after refresh %s (%+v)", got, p.Models)
	}
	if p.Revision != 2 {
		t.Fatalf("refresh changed the revision to %d", p.Revision)
	}
}

func TestPresets(t *testing.T) {
	if len(Presets()) != 13 {
		t.Fatalf("%d presets, the plan has 13", len(Presets()))
	}
	for _, p := range Presets() {
		if len(p.Regions) == 0 {
			t.Errorf("%s has no region", p.ID)
		}
		for _, r := range p.Regions {
			if r.Endpoints == (api.Endpoints{}) && !p.Custom {
				t.Errorf("%s/%s has no endpoint", p.ID, r.ID)
			}
		}
	}
	s := newStore(t, t.TempDir())
	// 预设 + 区域：端点取自预设，coding plan 用固定的模型列表（不联网）
	p, err := s.Create(context.Background(), api.ProviderSpec{ID: "ark", Preset: "volcengine", Region: "coding", Keys: []api.ProviderKeySpec{{Secret: "ark-12345678"}}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Endpoints.Anthropic != "https://ark.cn-beijing.volces.com/api/coding" || p.Name != "Volcengine Ark" || len(p.EnabledModels()) < 10 || p.ModelsError != "" {
		t.Fatalf("%+v", p.View())
	}
	if _, err := s.Create(context.Background(), api.ProviderSpec{ID: "k", Preset: "kimi", Region: "mars"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown region: %v", err)
	}
	if _, err := s.Create(context.Background(), api.ProviderSpec{ID: "k", Preset: "kimi"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("vendor preset without a key: %v", err)
	}
}

func TestAnthropicAndGeminiListing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/models" && r.Header.Get("x-api-key") == "ak" && r.Header.Get("anthropic-version") != "":
			if r.URL.Query().Get("after_id") == "" {
				w.Write([]byte(`{"data":[{"id":"claude-a"}],"has_more":true,"last_id":"claude-a"}`))
			} else {
				w.Write([]byte(`{"data":[{"id":"claude-b"}],"has_more":false,"last_id":"claude-b"}`))
			}
		case r.URL.Path == "/v1beta/models" && r.Header.Get("x-goog-api-key") == "gk":
			w.Write([]byte(`{"models":[{"name":"models/gemini-x","supportedGenerationMethods":["generateContent"]},{"name":"models/emb","supportedGenerationMethods":["embedContent"]}]}`))
		default:
			w.WriteHeader(401)
		}
	}))
	defer srv.Close()
	s := newStore(t, t.TempDir())
	a, err := s.Create(context.Background(), api.ProviderSpec{ID: "a", Endpoints: api.Endpoints{Anthropic: srv.URL}, Keys: []api.ProviderKeySpec{{Secret: "ak"}}})
	if err != nil || strings.Join(a.EnabledModels(), ",") != "claude-a,claude-b" {
		t.Fatalf("%v %v %q", a.EnabledModels(), err, a.ModelsError)
	}
	g, err := s.Create(context.Background(), api.ProviderSpec{ID: "g", Endpoints: api.Endpoints{Gemini: srv.URL + "/v1beta"}, Keys: []api.ProviderKeySpec{{Secret: "gk"}}})
	if err != nil || strings.Join(g.EnabledModels(), ",") != "gemini-x" {
		t.Fatalf("%v %v %q", g.EnabledModels(), err, g.ModelsError)
	}
}

func TestTestConnection(t *testing.T) {
	v := newVendor(t, "m1")
	s := newStore(t, t.TempDir())
	p, _ := s.Create(context.Background(), customSpec("p", v.URL, "sk-good-12345678"))
	r, err := s.Test(context.Background(), "p", "")
	if err != nil || len(r.Results) != 1 || !r.Results[0].OK || r.Results[0].Method != "models" || r.Results[0].KeyID != p.Keys[0].ID {
		t.Fatalf("%+v %v", r, err)
	}
	v.status = 401
	r, _ = s.Test(context.Background(), "p", p.Keys[0].ID)
	if r.Results[0].OK || r.Results[0].Status != 401 || !strings.Contains(r.Results[0].Error, "invalid api key") {
		t.Fatalf("%+v", r)
	}
	if _, err := s.Test(context.Background(), "p", "pk_none"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown key: %v", err)
	}
}

// 按 provider 的出站代理：指定代理时请求经它发出；direct 时不走环境变量里的代理。
func TestProviderProxy(t *testing.T) {
	var viaProxy atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 经 HTTP 代理的明文请求带着完整的 URL
		if r.URL.Host != "vendor.invalid" {
			w.WriteHeader(400)
			return
		}
		viaProxy.Add(1)
		io.WriteString(w, `{"data":[{"id":"proxied-model"}]}`)
	}))
	defer proxy.Close()
	s := newStore(t, t.TempDir())

	spec := customSpec("p", "http://vendor.invalid", "sk-12345678")
	spec.Proxy = "http://user:s3cret@" + strings.TrimPrefix(proxy.URL, "http://")
	p, err := s.Create(context.Background(), spec)
	if err != nil || strings.Join(p.EnabledModels(), ",") != "proxied-model" || viaProxy.Load() != 1 {
		t.Fatalf("%v %v %q (%d)", p.EnabledModels(), err, p.ModelsError, viaProxy.Load())
	}
	if view := p.View(); view.Proxy != "http://user:***@"+strings.TrimPrefix(proxy.URL, "http://") {
		t.Fatalf("proxy shown as %q", view.Proxy)
	}
	// 原样带回打了码的值：不变
	spec2 := customSpec("p", "http://vendor.invalid")
	spec2.Revision, spec2.Keys, spec2.Proxy = p.Revision, []api.ProviderKeySpec{{ID: p.Keys[0].ID}}, p.View().Proxy
	if p2, err := s.Update(context.Background(), "p", spec2); err != nil || p2.Proxy() != spec.Proxy {
		t.Fatalf("redacted proxy round trip: %q %v", p2.Proxy(), err)
	}

	// 代理、端点、key 都没变的修改不重新拉列表，所以还是 1 次
	if viaProxy.Load() != 1 {
		t.Fatalf("unchanged update refetched (%d)", viaProxy.Load())
	}
	// 跟随环境变量（ALL_PROXY）和 direct
	t.Setenv("ALL_PROXY", proxy.URL)
	e, err := s.Create(context.Background(), customSpec("env", "http://vendor.invalid", "sk-12345678"))
	if err != nil || e.ModelsError != "" || viaProxy.Load() != 2 {
		t.Fatalf("env proxy: %q %v (%d)", e.ModelsError, err, viaProxy.Load())
	}
	d := customSpec("direct", "http://vendor.invalid", "sk-12345678")
	d.Proxy = "direct"
	dp, err := s.Create(context.Background(), d)
	if err != nil || dp.ModelsError == "" || viaProxy.Load() != 2 {
		t.Fatalf("direct went through the proxy: %q (%d)", dp.ModelsError, viaProxy.Load())
	}
}

func TestDeleteAndCanDelete(t *testing.T) {
	v := newVendor(t, "m1")
	s := newStore(t, t.TempDir())
	s.Create(context.Background(), customSpec("p", v.URL, "sk-12345678"))
	s.CanDelete = func(id string) error { return errors.New("used by group/daily") }
	if err := s.Delete("p"); err == nil {
		t.Fatal("CanDelete ignored")
	}
	s.CanDelete = nil
	if err := s.Delete("p"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("p"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("twice: %v", err)
	}
}

func TestValidation(t *testing.T) {
	base := func() api.ProviderSpec { return customSpec("p", "https://example.com", "sk-1") }
	cases := map[string]func(*api.ProviderSpec){
		"no endpoint":    func(s *api.ProviderSpec) { s.Endpoints = api.Endpoints{} },
		"bad endpoint":   func(s *api.ProviderSpec) { s.Endpoints.Chat = "ftp://x" },
		"query":          func(s *api.ProviderSpec) { s.Endpoints.Chat = "https://x/v1?a=b" },
		"routing":        func(s *api.ProviderSpec) { s.Routing = "random" },
		"queueWait":      func(s *api.ProviderSpec) { s.QueueWait = "1h" },
		"header":         func(s *api.ProviderSpec) { s.Headers = map[string]string{"bad name": "x"} },
		"extraBody":      func(s *api.ProviderSpec) { s.ExtraBody = json.RawMessage(`[1]`) },
		"priceRate":      func(s *api.ProviderSpec) { s.PriceRate = -1 },
		"proxy":          func(s *api.ProviderSpec) { s.Proxy = "ftp://p" },
		"dup model":      func(s *api.ProviderSpec) { s.Models = []api.ProviderModel{{ID: "a"}, {ID: "a"}} },
		"unknown preset": func(s *api.ProviderSpec) { s.Preset = "nope" },
	}
	s := newStore(t, t.TempDir())
	for name, mut := range cases {
		spec := base()
		mut(&spec)
		if _, err := s.Create(context.Background(), spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
