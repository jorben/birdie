package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/daemon/config"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// W7：管理 API 建路由组，经推理端口按组路由；GET /groups 带自动发现组；provider 被组引用时不能删除，
// 改名时组的成员跟着改；重启后组还在。
func TestGroupsThroughAdminAPI(t *testing.T) {
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Write([]byte(`{"data":[{"id":"shared-model"}]}`))
			return
		}
		b, _ := io.ReadAll(r.Body)
		model := "?"
		if i := strings.Index(string(b), `"model":"`); i >= 0 {
			model = strings.SplitN(string(b)[i+9:], `"`, 2)[0]
		}
		w.Write([]byte(`{"id":"x","model":"` + model + `","choices":[{"message":{"role":"assistant","content":"from ` + model + `"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`))
	}))
	defer vendor.Close()
	d := start(t, nil, Options{})
	c, _ := d.addHeader(t, "laptop")
	ctx := context.Background()
	for _, id := range []string{"p", "q"} {
		if _, err := c.CreateProvider(ctx, api.ProviderSpec{ID: id, Endpoints: api.Endpoints{Chat: vendor.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-" + id}}}); err != nil {
			t.Fatal(err)
		}
	}
	events, _ := c.Events(ctx, 0)
	defer events.Close()
	g, err := c.CreateGroup(ctx, api.GroupSpec{ID: "daily", Name: "Daily", Members: []string{"p/alpha", "q/beta:high"}})
	if err != nil || g.Revision != 1 || g.Routing != "order" || len(g.Missing) != 0 {
		t.Fatalf("%+v %v", g, err)
	}
	for {
		if ev := next(t, events); ev.Type == api.EventConfigChanged && strings.Contains(string(ev.Data), "groups") {
			break
		}
	}
	if _, err := c.CreateGroup(ctx, api.GroupSpec{ID: "bad", Members: []string{"nope/m"}}); !client.IsCode(err, api.CodeInvalidArgument) {
		t.Fatalf("unknown provider: %v", err)
	}
	gs, _ := c.Groups(ctx)
	var auto *api.Group
	for i := range gs {
		if gs[i].Auto {
			auto = &gs[i]
		}
	}
	if len(gs) != 2 || auto == nil || auto.ID != "shared-model" || strings.Join(auto.Members, ",") != "p/shared-model,q/shared-model" {
		t.Fatalf("groups %+v", gs)
	}
	ms, _ := c.Models(ctx)
	kinds := map[string]string{}
	for _, m := range ms {
		kinds[m.ID] = m.Kind
	}
	if kinds["group/daily"] != "group" || kinds["auto/shared-model"] != "auto" {
		t.Fatalf("models %v", kinds)
	}

	key, _ := c.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	ask := func(model string) (int, string) {
		req, _ := http.NewRequest("POST", "http://"+d.rt.Listen+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+key.Secret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if status, body := ask("group/daily"); status != 200 || !strings.Contains(body, "from alpha") {
		t.Fatalf("%d %s", status, body)
	}
	if status, body := ask("shared-model"); status != 200 || !strings.Contains(body, "from shared-model") {
		t.Fatalf("auto: %d %s", status, body)
	}
	if rs, _ := c.Routes(ctx, 1); rs[0].Model != "auto/shared-model" {
		t.Fatalf("route %+v", rs[0])
	}

	// provider 被引用：不能删除，错误里列出组
	if err := c.DeleteProvider(ctx, "q"); !client.IsCode(err, api.CodeInUse) || !strings.Contains(err.Error(), "group/daily") {
		t.Fatalf("delete referenced provider: %v", err)
	}
	// provider 改名：成员跟着改
	q, _ := c.Provider(ctx, "q")
	if _, err := c.UpdateProvider(ctx, "q", api.ProviderSpec{ID: "q2", Endpoints: q.Endpoints, Revision: q.Revision, Keys: []api.ProviderKeySpec{{ID: q.Keys[0].ID}}}); err != nil {
		t.Fatal(err)
	}
	if g, _ = c.Group(ctx, "daily"); g.Members[1] != "q2/beta:high" || g.Revision != 2 {
		t.Fatalf("after provider rename %+v", g)
	}
	// 修改：旧 revision 冲突
	if _, err := c.UpdateGroup(ctx, "daily", api.GroupSpec{Members: []string{"p/alpha"}, Revision: 1}); !client.IsCode(err, api.CodeRevisionConflict) {
		t.Fatalf("stale: %v", err)
	}
	if g, err = c.UpdateGroup(ctx, "daily", api.GroupSpec{Members: []string{"q2/beta", "p/alpha"}, Routing: "rotate", Revision: g.Revision}); err != nil || g.Routing != "rotate" {
		t.Fatalf("%+v %v", g, err)
	}

	dataDir := d.cfg.DataDir
	d.stop(t)
	d2 := start(t, func(cfg *config.Config) {
		cfg.DataDir = dataDir
		cfg.ControlSocket = filepath.Join(dataDir, "birdied.sock")
	}, Options{})
	c2, _ := d2.addHeader(t, "laptop2")
	if g, err := c2.Group(ctx, "daily"); err != nil || g.Members[0] != "q2/beta" {
		t.Fatalf("after restart %+v %v", g, err)
	}
	if err := c2.DeleteGroup(ctx, "daily"); err != nil {
		t.Fatal(err)
	}
	if err := c2.DeleteProvider(ctx, "q2"); err != nil {
		t.Fatalf("provider free after the group went: %v", err)
	}
}
