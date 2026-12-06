package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// GET/PUT /settings：默认取启动参数；改了 firstByteTimeout 立即生效（卡住的上游在新的上限返回 504）；
// 旧 revision 冲突；重启后保留，启动参数不再起作用。
func TestSettingsThroughAdminAPI(t *testing.T) {
	release := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.NotFound(w, r)
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer hang.Close()
	defer close(release)
	d := start(t, func(cfg *config.Config) { cfg.FirstByteTimeout = 55 * time.Second }, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()
	s, err := c.Settings(ctx)
	if err != nil || s.FirstByteTimeout != "55s" || s.UsageRetentionMonths != 0 || s.Revision != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := c.UpdateSettings(ctx, api.Settings{FirstByteTimeout: "soon"}); !client.IsCode(err, api.CodeInvalidArgument) {
		t.Fatalf("bad value: %v", err)
	}
	s, err = c.UpdateSettings(ctx, api.Settings{FirstByteTimeout: "300ms", UsageRetentionMonths: 12})
	if err != nil || s.Revision != 1 || s.FirstByteTimeout != "300ms" {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := c.UpdateSettings(ctx, api.Settings{FirstByteTimeout: "1s"}); !client.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: "h", Endpoints: api.Endpoints{Chat: hang.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-h"}}}); err != nil {
		t.Fatal(err)
	}
	key, _ := c.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	req, _ := http.NewRequest("POST", "http://"+d.rt.Listen+"/v1/chat/completions", strings.NewReader(`{"model":"h/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key.Secret)
	began := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 504 || time.Since(began) > 5*time.Second {
		t.Fatalf("%d after %v: %s", resp.StatusCode, time.Since(began), b)
	}

	dataDir := d.cfg.DataDir
	d.stop(t)
	d2 := start(t, func(cfg *config.Config) {
		cfg.DataDir = dataDir
		cfg.ControlSocket = filepath.Join(dataDir, "birdied.sock")
		cfg.FirstByteTimeout = 99 * time.Second
	}, Options{})
	c2, _ := d2.addHeader(t, "laptop2")
	if s, _ := c2.Settings(ctx); s.FirstByteTimeout != "300ms" || s.UsageRetentionMonths != 12 || s.Revision != 1 {
		t.Fatalf("after restart %+v", s)
	}
}
