package desktop

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/jorben/birdie/internal/desktop/pages"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

func (w *world) provider(id string, models ...string) {
	w.t.Helper()
	up := testdaemon.Upstream(w.t, models...)
	if _, err := w.admin.CreateProvider(context.Background(), api.ProviderSpec{ID: id, Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-" + id + "-0123456789"}}}); err != nil {
		w.t.Fatal(err)
	}
}

// infer 用 key 发一次推理请求。
func (w *world) infer(key, model string) {
	w.t.Helper()
	req, _ := http.NewRequest(http.MethodPost, w.d.InferenceURL()+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		w.t.Fatalf("inference: %v %v", resp, err)
	}
	resp.Body.Close()
}

// 路由组页（W6）：嵌套组的树；新建组、加成员、拖拽排序和按钮排序、保存；自动发现组只读。
func TestGroupsPage(t *testing.T) {
	w := newWorld(t, "en")
	ctx := context.Background()
	w.provider("one", "fast", "slow")
	w.provider("two", "fast")
	if _, err := w.admin.CreateGroup(ctx, api.GroupSpec{ID: "inner", Members: []string{"one/slow"}}); err != nil {
		t.Fatal(err)
	}
	w.page(pages.Groups)
	w.waitFor("groups", func() bool { return w.contains("group/inner") })
	w.has("auto/fast")
	w.click("New group")
	w.fill("ID (agents ask for group/<id>)", "coding")
	w.choose("First member (add more after)", "one/fast")
	w.click("Create")
	w.waitFor("the new group selected", func() bool { return w.contains("Members, first tried first") })
	for _, member := range []string{"two/fast", "group/inner"} {
		w.choose("Add a member", member)
		w.click("Add")
	}
	w.has("one/fast", "two/fast", "group/inner")
	// 拖拽：把 group/inner（第三个）拖到最前面
	from, ok1 := findLast(w, "group/inner")
	to, ok2 := findLast(w, "one/fast")
	if !ok1 || !ok2 {
		t.Fatal("members not found")
	}
	drag(w, from.X+from.W/2, from.Y+from.H/2, to.X+to.W/2, to.Y+2)
	// 按钮：把 two/fast 上移一格
	w.click("Move two/fast up")
	w.shot("groups-edit-en")
	w.click("Save")
	w.waitFor("saved", func() bool { return w.contains("Saved.") })
	g, err := w.admin.Group(ctx, "coding")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"group/inner", "two/fast", "one/fast"}; !slices.Equal(g.Members, want) {
		t.Fatalf("members %v, want %v", g.Members, want)
	}
	// 树里 coding 展开后能看到嵌套的 inner 和它的成员
	w.click("group/coding")
	w.has("one/slow")
	w.shot("groups-tree-en")
	// 自动发现组只读
	w.click("auto/fast")
	w.has("Found automatically")
	if w.contains("Members, first tried first") {
		t.Fatal("auto group is editable")
	}
}

// findLast 是最下面那个显示 s 的元素（树里也有同名的项，成员列表在它下面）。
func findLast(w *world, s string) (ui.Rect, bool) {
	var best ui.Rect
	ok := false
	for _, a := range w.tt.AccessAll() {
		if a.Name == s && a.Bounds.W > 0 && (!ok || a.Bounds.Y > best.Y) {
			best, ok = a.Bounds, true
		}
	}
	return best, ok
}

// drag 按住 (x1,y1) 拖到 (x2,y2) 放开。
func drag(w *world, x1, y1, x2, y2 float32) {
	w.tt.Press(x1, y1)
	for i := 1; i <= 8; i++ {
		f := float32(i) / 8
		w.tt.Move(x1+(x2-x1)*f, y1+(y2-y1)*f)
	}
	w.tt.Release(x2, y2)
	w.settle()
}

// 路由页：新的请求实时出现（SSE route），详情里有候选和谁回答的。
func TestRoutesPage(t *testing.T) {
	w := newWorld(t, "zh-Hans")
	ctx := context.Background()
	w.provider("up", "fast")
	key, err := w.admin.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	w.page(pages.Routes)
	w.waitFor("empty", func() bool { return w.contains("还没有请求") })
	w.infer(key.Secret, "up/fast")
	w.waitFor("a live trace", func() bool { return w.contains("up/fast") && w.contains("200") })
	if w.contains("up/up/fast") {
		t.Fatal("the answering attempt shows the provider twice")
	}
	w.shot("routes-zh-Hans")
	for _, a := range w.tt.AccessAll() {
		if strings.HasPrefix(a.Name, "详情 ") {
			w.click(a.Name)
			break
		}
	}
	w.has("up/fast 的路由", "chat")
	if w.contains("up/up/fast") {
		t.Fatal("the attempt in the detail shows the provider twice")
	}
	w.shot("routes-detail-zh-Hans")
}

// 用量页：按本机时区汇总，和 /usage/summary 的结果一致；明细滚动加载（游标分页）。
func TestUsagePage(t *testing.T) {
	w := newWorld(t, "en")
	ctx := context.Background()
	w.provider("up", "fast")
	key, err := w.admin.IssueKey(ctx, api.KeyCreate{Name: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 55; i++ {
		w.infer(key.Secret, "up/fast")
	}
	var sum api.UsageSummary
	w.waitFor("usage indexed", func() bool {
		sum, err = w.admin.UsageSummary(ctx, client.UsageQuery{By: []string{"day"}, TZ: pages.LocalTZ(), From: ""})
		return err == nil && sum.Total.Requests == 55
	})
	w.page(pages.Usage)
	w.waitFor("totals", func() bool { return w.contains("55 requests") })
	w.has(fmt.Sprintf("$%.4f", sum.Total.Cost), "By model", "up/fast")
	w.shot("usage-en")
	rows := func() int {
		n := 0
		for _, s := range w.tt.Texts() {
			if s == "up/fast" {
				n++
			}
		}
		return n
	}
	before := rows()
	w.click("Load more")
	w.waitFor("the next page", func() bool { return rows() > before })
	if w.contains("Load more") {
		t.Errorf("Load more still offered after the last page")
	}
}
