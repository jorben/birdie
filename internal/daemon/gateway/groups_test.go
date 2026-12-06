package gateway

import (
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/daemon/group"
	"github.com/jorben/birdie/internal/daemon/routing"
	"github.com/jorben/birdie/pkg/api"
)

// withGroups 给 env 加上路由组存储，建好 specs 里的组。
func (e *env) withGroups(t *testing.T, specs ...api.GroupSpec) {
	t.Helper()
	gs, err := group.Load(filepath.Join(t.TempDir(), group.File), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	e.gw.Groups = gs
	for _, s := range specs {
		if _, err := gs.Create(s); err != nil {
			t.Fatal(err)
		}
	}
}

func modelsList(t *testing.T, e *env, key string) map[string]bool {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	out := map[string]bool{}
	for _, d := range mustMap(t, string(b))["data"].([]any) {
		out[s(d.(map[string]any)["id"])] = true
	}
	return out
}

// 组的候选是所有成员的所有 key：rotate 依次轮到每一个，发给上游的是各成员自己的模型 id；
// 成员带的档位固定这个成员的推理档位。
func TestGroupRotatesAcrossMembers(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c")
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"p/model-one", "q/model-two"}, Routing: "rotate"})
	for i := 0; i < 3; i++ {
		if status, body, _ := e.do("chat", "group/g", false, chatBody("group/g", false)); status != 200 {
			t.Fatalf("%d %s", status, body)
		}
	}
	if got := strings.Join(v.usedKeys(), ","); got != "a,b,c" {
		t.Fatalf("keys %s", got)
	}
	if got := strings.Join(v.usedModels(), ","); got != "model-one,model-one,model-two" {
		t.Fatalf("models %s", got)
	}
	tr := e.lastTrace()
	if tr.Model != "group/g" || tr.Routing != "rotate" || tr.Attempts[0].Model != "q/model-two" {
		t.Fatalf("trace %+v", tr)
	}
	// 用量：requested 是组名，model 是成员的模型
	if rec := e.rec.last(); rec.Requested != "group/g" || rec.Model != "model-two" || rec.Provider != "q" {
		t.Fatalf("usage %+v", rec)
	}
	if m := modelsList(t, e, e.key); !m["group/g"] {
		t.Fatalf("/v1/models %v", m)
	}
}

// 按顺序：第一个成员的 key 都失败时换到下一个成员；5xx 只在换了成员成功后才给失败的 key 记冷却。
func TestGroupFailsOverBetweenMembers(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "500")
	v.set("b", "429")
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a", "b")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c")
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"p/m", "q/m"}})
	status, body, _ := e.do("anthropic", "group/g", true, anthBody("group/g", true))
	if status != 200 || !strings.Contains(body, "hello") {
		t.Fatalf("%d %s", status, body)
	}
	tr := e.lastTrace()
	if attemptsOf(tr) != "a:500:server b:429:rate c:200" || tr.Attempts[2].Model != "q/m" {
		t.Fatalf("trace %s", attemptsOf(tr))
	}
	if _, ok := e.gw.Router.Rests.Resting("p/" + keyIDByName(t, e, "p", "a")); !ok {
		t.Fatal("a not rested although another member answered")
	}
}

// 成员的上游协议可以不同：Anthropic 客户端经组轮流到 Responses 上游和 Chat 上游，各自转换。
func TestGroupMixesProtocols(t *testing.T) {
	e := newEnv(t)
	e.withGroups(t, api.GroupSpec{ID: "mix", Members: []string{"up-responses/up-model", "up-chat/up-model"}, Routing: "rotate"})
	for i := 0; i < 2; i++ {
		// 两次请求的对话开头相同，亲和会把第二次粘在第一个成员上；清掉它，让 rotate 轮到下一个
		e.gw.Router.Affinity = routing.LoadAffinity("", slog.New(slog.DiscardHandler))
		status, body, _ := e.do("anthropic", "group/mix", false, firstRequest("anthropic", "group/mix", false))
		if status != 200 || readReply(t, "anthropic", false, body).text != "Checking the weather." {
			t.Fatalf("turn %d: %d %s", i, status, body)
		}
	}
	if e.up.last("responses") == nil || e.up.last("chat") == nil {
		t.Fatal("both members should have been asked")
	}
	if tr := e.lastTrace(); tr.UpstreamProtocol != "chat" {
		t.Fatalf("trace %+v", tr)
	}
}

// 同一会话粘在同一个成员的同一个 key 上（亲和），即使组按 rotate。
func TestGroupAffinity(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c")
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"p/m1", "q/m2"}, Routing: "rotate"})
	send := func() string {
		req, _ := http.NewRequest("POST", e.srv.URL+"/v1/chat/completions", strings.NewReader(chatBody("group/g", false)))
		req.Header.Set("Authorization", "Bearer "+e.key)
		req.Header.Set("X-Birdie-Session", "conv-1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		m := v.usedModels()
		return m[len(m)-1]
	}
	first := send()
	for i := 0; i < 4; i++ {
		if got := send(); got != first {
			t.Fatalf("conversation moved from %s to %s", first, got)
		}
	}
	if e.lastTrace().Affinity != "kept" {
		t.Fatal("affinity not noted")
	}
}

// 嵌套的组、成员的固定档位、auto/<model> 成员。
func TestNestedGroupsAndMemberEffort(t *testing.T) {
	e := newEnv(t)
	e.withGroups(t,
		api.GroupSpec{ID: "inner", Members: []string{"up-chat/up-model:high"}},
		api.GroupSpec{ID: "outer", Members: []string{"group/inner"}},
	)
	if status, body, _ := e.do("chat", "group/outer:low", false, firstRequest("chat", "group/outer:low", false)); status != 200 {
		t.Fatalf("%d %s", status, body)
	}
	// 成员固定的 high 优先于请求后缀的 low
	if req := e.up.last("chat"); req["reasoning_effort"] != "high" || req["model"] != "up-model" {
		t.Fatalf("%v %v", req["reasoning_effort"], req["model"])
	}
	if status, _, _ := e.do("chat", "group/nope", false, firstRequest("chat", "group/nope", false)); status != 404 {
		t.Fatalf("unknown group: %d", status)
	}
}

// 裸模型名有两个 provider 提供：等同 auto/<model>，第一个失败时换到第二个；auto/<model> 出现在
// /v1/models 里。
func TestAutoGroup(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	v.set("a", "500")
	shared := []api.ProviderModel{{ID: "shared"}}
	e.addKeyed(t, v, "p", api.ProviderSpec{Models: shared}, "a")
	e.addKeyed(t, v, "q", api.ProviderSpec{Models: shared}, "c")
	for _, name := range []string{"shared", "auto/shared"} {
		status, body, _ := e.do("chat", name, false, chatBody(name, false))
		if status != 200 {
			t.Fatalf("%s: %d %s", name, status, body)
		}
		if tr := e.lastTrace(); tr.Model != "auto/shared" || attemptsOf(tr) != "c:200" && attemptsOf(tr) != "a:500:server c:200" {
			t.Fatalf("%s: trace %s %s", name, tr.Model, attemptsOf(tr))
		}
	}
	if m := modelsList(t, e, e.key); !m["auto/shared"] || !m["p/shared"] {
		t.Fatalf("/v1/models %v", m)
	}
}

// API Key 的模型限制：允许组名就是全部成员；只允许某个成员时只试它；一个成员都不允许时 403。
func TestGroupKeyLimits(t *testing.T) {
	e := newEnv(t)
	v := newKeyedVendor(t)
	e.addKeyed(t, v, "p", api.ProviderSpec{}, "a")
	e.addKeyed(t, v, "q", api.ProviderSpec{}, "c")
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"p/m", "q/m"}, Routing: "rotate"})
	_, onlyQ, _ := e.a.Keys.Issue("ah_test", "only-q", []string{"q/m"})
	_, wholeGroup, _ := e.a.Keys.Issue("ah_test", "group", []string{"group/g"})
	_, other, _ := e.a.Keys.Issue("ah_test", "other", []string{"p/elsewhere"})
	e.key = onlyQ
	for i := 0; i < 3; i++ {
		e.do("chat", "group/g", false, chatBody("group/g", false))
	}
	if got := strings.Join(v.usedKeys(), ","); got != "c,c,c" {
		t.Fatalf("only q allowed, used %s", got)
	}
	if m := modelsList(t, e, onlyQ); m["group/g"] {
		t.Fatal("group listed for a key that may not use it")
	}
	e.key = wholeGroup
	if status, _, _ := e.do("chat", "group/g", false, chatBody("group/g", false)); status != 200 {
		t.Fatal(status)
	}
	if m := modelsList(t, e, wholeGroup); !m["group/g"] || m["p/m"] {
		t.Fatalf("%v", m)
	}
	e.key = other
	if status, _, _ := e.do("chat", "group/g", false, chatBody("group/g", false)); status != 403 {
		t.Fatalf("no member allowed: %d", status)
	}
}

// 某个成员接不了这个请求（previous_response_id 只能原样转发到 Responses 上游）：跳过它，换下一个成员。
func TestGroupSkipsMemberThatCantTakeTheRequest(t *testing.T) {
	e := newEnv(t)
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"up-chat/up-model", "up-responses/up-model"}})
	body := `{"model":"group/g","previous_response_id":"resp_abc","input":"next"}`
	status, out, _ := e.do("responses", "group/g", false, body)
	if status != 200 {
		t.Fatalf("%d %s", status, out)
	}
	tr := e.lastTrace()
	if len(tr.Attempts) != 2 || tr.Attempts[0].Why != "invalid" || tr.Attempts[1].Model != "up-responses/up-model" {
		t.Fatalf("trace %+v", tr.Attempts)
	}
	// 所有成员都接不了：400 和原因
	e.withGroups(t, api.GroupSpec{ID: "g", Members: []string{"up-chat/up-model"}})
	if status, out, _ := e.do("responses", "group/g", false, body); status != 400 || !strings.Contains(out, "previous_response_id") {
		t.Fatalf("%d %s", status, out)
	}
}
