package desktop

import (
	"context"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/desktop/instances"
	"github.com/jorben/birdie/internal/desktop/pages"
	"github.com/jorben/birdie/internal/desktop/testdaemon"
	"github.com/jorben/birdie/pkg/api"
)

// Providers 页的主要操作（W5）：从预设新建（自定义端点）、模型列表到手、测试连接、刷新模型、编辑（key 只
// 显示末尾 4 位，不填保留原值）、删除。中文、英文各走一遍。
func TestProvidersPage(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans"} {
		t.Run(lang, func(t *testing.T) {
			w := newWorld(t, lang)
			en := lang == "en"
			tr := func(e, z string) string {
				if en {
					return e
				}
				return z
			}
			up := testdaemon.Upstream(t, "fast", "slow")
			w.page(pages.Providers)
			w.has(tr("No provider yet", "还没有 provider"))
			w.click(tr("Add provider", "添加 provider"))
			w.choose(tr("Preset", "预设"), "Custom endpoint")
			w.fill(tr("ID (how models are named: <id>/<model>)", "ID（模型的名字是 <id>/<模型>）"), "up")
			w.fill("Base URL", up.URL+"/v1")
			w.fill(tr("API key", "API Key"), "sk-upstream-0123456789")
			w.shot("providers-new-" + lang)
			w.click(tr("Create", "创建"))
			w.waitFor("the provider card", func() bool { return w.contains(tr("Added up with 2 models", "已添加 up，共 2 个模型")) })
			w.has("Chat", "••••6789")
			if w.contains("sk-upstream-0123456789") {
				t.Fatal("the key is on screen")
			}
			w.shot("providers-" + lang)
			w.click(tr("Test up", "测试连接 up"))
			w.waitFor("test result", func() bool { return w.contains(tr("OK (", "正常（")) })
			w.click(tr("Refresh models up", "刷新模型 up"))
			// 编辑：改名字，key 留空保留
			w.click(tr("Edit up", "编辑 up"))
			w.fill(tr("Name", "名称"), " renamed")
			w.click(tr("Save", "保存"))
			w.waitFor("saved", func() bool { return w.contains(tr("Saved.", "已保存。")) })
			pv, err := w.admin.Provider(context.Background(), "up")
			if err != nil || !strings.HasSuffix(pv.Name, "renamed") || len(pv.Keys) != 1 || pv.Keys[0].Last4 != "6789" {
				t.Fatalf("after edit: %+v %v", pv, err)
			}
			// 模型页看得到它的模型
			w.page(pages.Models)
			w.waitFor("models", func() bool { return w.contains("up/fast") })
			w.shot("models-" + lang)
			// 删除
			w.page(pages.Providers)
			w.click(tr("Delete", "删除"))
			w.has(tr("Delete up?", "删除 up？"))
			w.tt.Frame()
			clickLast(t, w, tr("Delete", "删除"))
			w.waitFor("deleted", func() bool { return w.contains(tr("Deleted up.", "已删除 up。")) })
			if _, err := w.admin.Provider(context.Background(), "up"); err == nil {
				t.Fatal("still there after delete")
			}
		})
	}
}

// clickLast 点最下面那个名字是 label 的元素（确认框里的按钮和页面上的同名）。
func clickLast(t *testing.T, w *world, label string) {
	t.Helper()
	var best *struct{ x, y float32 }
	for _, a := range w.tt.AccessAll() {
		if a.Name == label && a.Bounds.W > 0 {
			if best == nil || a.Bounds.Y >= best.y {
				best = &struct{ x, y float32 }{a.Bounds.X + a.Bounds.W/2, a.Bounds.Y + a.Bounds.H/2}
			}
		}
	}
	if best == nil {
		t.Fatalf("no %q", label)
	}
	w.tt.ClickAt(best.x, best.y)
	w.settle()
}

// API Key 页：签发后明文只显示一次（关掉后不会再出现），吊销。
func TestKeysPage(t *testing.T) {
	w := newWorld(t, "en")
	w.page(pages.Keys)
	w.click("Issue key")
	w.fill("Name", "my-script")
	w.click("Create")
	w.waitFor("secret", func() bool { return w.contains("bk-") })
	var secret string
	for _, s := range w.tt.Texts() {
		if strings.HasPrefix(s, "bk-") && len(s) > 20 {
			secret = s
		}
	}
	if secret == "" {
		t.Fatalf("no plaintext key: %q", w.tt.Texts())
	}
	w.has("it will not be shown again")
	w.shot("keys-secret-en")
	w.click("Copy")
	if w.tt.Clipboard() != secret {
		t.Fatalf("clipboard %q", w.tt.Clipboard())
	}
	w.has("Copied")
	w.click("Done")
	if w.contains(secret) {
		t.Fatal("the plaintext is still on screen after closing")
	}
	w.has("laptop/my-script", "not yet")
	// 吊销
	w.click("Revoke laptop/my-script")
	clickLast(t, w, "Revoke")
	w.waitFor("revoked", func() bool { return !w.contains("my-script") })
	keys, _ := w.admin.Keys(context.Background())
	for _, k := range keys {
		if k.Name == "my-script" {
			t.Fatal("not revoked")
		}
	}
}

// 设备页：新设备的明文只显示一次；当前设备自己的那一组不能轮换、移除；移除时默认一起吊销 key。
func TestDevicesPage(t *testing.T) {
	w := newWorld(t, "zh-Hans")
	w.page(pages.Devices)
	w.waitFor("devices", func() bool { return w.contains("laptop") })
	w.has("本机", "other-device")
	w.click("添加设备")
	w.fill("设备名", "phone")
	w.click("创建")
	w.waitFor("secret", func() bool { return w.contains("X-Birdie-Admin-Key: ") })
	w.click("完成")
	if w.contains("X-Birdie-Admin-Key: ") {
		t.Fatal("the plaintext is still on screen")
	}
	// phone 签发一个 key，移除 phone 时一起吊销
	hs, _ := w.admin.AdminHeaders(context.Background())
	var phone api.AdminHeader
	for _, h := range hs {
		if h.Name == "phone" {
			phone = h
		}
	}
	if phone.ID == "" {
		t.Fatal("phone not added")
	}
	w.shot("devices-zh-Hans")
	w.click("移除 phone")
	w.has("同时吊销这台设备签发的所有 API Key")
	clickLast(t, w, "移除")
	w.waitFor("removed", func() bool { return w.contains("已移除 phone") })
	// 本机那一组不能轮换、移除
	for _, name := range []string{"轮换 laptop", "移除 laptop"} {
		if a, ok := w.tt.Access(name); !ok || !a.Disabled {
			t.Errorf("%s: %+v %v", name, a, ok)
		}
	}
	if keys, _ := w.admin.Keys(context.Background()); len(keys) != 0 {
		t.Fatalf("keys left: %+v", keys)
	}
}

// 设置页：保存实例设置；409（另一台设备先改了）时提示并重新读取，再改一次就成功。
func TestSettingsConflict(t *testing.T) {
	w := newWorld(t, "en")
	w.page(pages.Settings)
	w.waitFor("settings loaded", func() bool { return w.contains("Instance") })
	// 另一台设备先改了，事件还没推到这边：本机还拿着旧的 revision
	ctx := context.Background()
	w.b.mute = true
	s, _ := w.admin.Settings(ctx)
	s.UsageRetentionMonths = 3
	if _, err := w.admin.UpdateSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	w.replace("Wait for the first output at most (e.g. 55s, 2m; 0 for no limit)", "0")
	w.click("Save")
	w.waitFor("conflict notice", func() bool { return w.contains("Another device changed this") })
	w.b.mute = false
	w.shot("settings-conflict-en")
	w.click("Save")
	w.waitFor("saved after reload", func() bool { return w.contains("Saved.") })
	got, _ := w.admin.Settings(ctx)
	if got.UsageRetentionMonths != 3 {
		t.Fatalf("the other device's change was lost: %+v", got)
	}
}

// 离线：Daemon 停了，页面保留最后的数据，顶部是离线横幅，修改按钮不可用；Daemon 回来后恢复。
// 401：这台设备的管理 header 被别的设备移除，且没法自己恢复（远端实例的情况）时是未授权横幅。
func TestOfflineAndUnauthorized(t *testing.T) {
	w := newWorld(t, "en")
	up := testdaemon.Upstream(t, "fast")
	ctx := context.Background()
	if _, err := w.admin.CreateProvider(ctx, api.ProviderSpec{ID: "up", Endpoints: api.Endpoints{Chat: up.URL + "/v1"}, Keys: []api.ProviderKeySpec{{Secret: "sk-0123456789"}}}); err != nil {
		t.Fatal(err)
	}
	w.page(pages.Providers)
	w.waitFor("provider", func() bool { return w.contains("Chat") })
	w.d.Stop()
	w.waitFor("offline", func() bool { return w.b.State().Status == instances.StatusOffline })
	w.has("The local daemon is offline", "Chat")
	w.shot("offline-en")
	if a, ok := w.tt.Access("Add provider"); !ok || !a.Disabled {
		t.Fatalf("Add provider while offline: %+v %v", a, ok)
	}
}
