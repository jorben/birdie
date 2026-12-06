package fakeplugin

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jorben/birdie/pkg/plugin"
	"github.com/jorben/birdie/pkg/plugin/decl"
	"github.com/jorben/birdie/pkg/plugin/plugintest"
)

func chatBody(model string) []byte {
	return []byte(fmt.Sprintf(`{"model":%q,"stream":true,"messages":[{"role":"user","content":"hi"}]}`, model))
}

// 用 plugintest 的骨架跑一遍：浏览器授权（paste）和设备码两种方式。
func TestFlow(t *testing.T) {
	v := plugintest.NewVendor(t)
	t.Setenv("FAKEPLUGIN_VENDOR", v.URL)
	p, err := New(plugintest.NewHost(t))
	if err != nil {
		t.Fatal(err)
	}
	cred := plugintest.Flow(t, p, plugintest.FlowOptions{Method: "browser", Body: chatBody, Complete: func(s plugin.AuthStart) string {
		cb, err := v.Approve(s.URL, "user-1", "one@example.com")
		if err != nil {
			t.Fatal(err)
		}
		return cb
	}})
	if cred.Subject != "user-1" || cred.Display != "one@example.com" || cred.RefreshAfter.IsZero() {
		t.Fatalf("%+v", cred)
	}
	cred = plugintest.Flow(t, p, plugintest.FlowOptions{Method: "device", Body: chatBody, Complete: func(s plugin.AuthStart) string {
		go v.ApproveDevice(s.UserCode, "user-2", "two@example.com")
		return ""
	}})
	if cred.Subject != "user-2" {
		t.Fatalf("%+v", cred)
	}
	// refresh token 轮换：刷新后旧的作废，再用旧凭证刷新得到“要重新授权”
	ctx := context.Background()
	fresh, err := p.Refresh(ctx, cred)
	if err != nil || fresh.Subject != "user-2" {
		t.Fatalf("%+v %v", fresh, err)
	}
	if _, err := p.Refresh(ctx, cred); plugin.CodeOf(err) != decl.ErrNeedsReauth {
		t.Fatalf("stale refresh token: %v", err)
	}
	v.ExpireAccess()
	if _, err := p.Models(ctx, fresh); !errors.Is(err, plugin.ErrUnauthorized) {
		t.Fatalf("expired access: %v", err)
	}
}
