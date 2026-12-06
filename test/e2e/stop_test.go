package e2e

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/pkg/api"
)

// birdied stop：Daemon 退出、清理 runtime.json 和控制 socket，退出码 0（docs/m2/01-plan.md §5.8）。
// 没在运行时退出码 2；--no-wait 发起就返回。Windows 上也一样：这是桌面端在那里唯一的优雅停止办法。
func TestStop(t *testing.T) {
	dir := shortDir(t)
	if code, _, errOut := birdied(t, "stop", "--data-dir", dir); code != 2 || !strings.Contains(errOut, "not running") {
		t.Fatalf("not running: exit %d %s", code, errOut)
	}
	d := start(t, dir)
	code, out, errOut := birdied(t, "stop", "--data-dir", dir)
	if code != 0 || !strings.Contains(out, "stopped") {
		t.Fatalf("stop: exit %d %s %s", code, out, errOut)
	}
	if err, exited := d.wait(10 * time.Second); !exited || err != nil {
		t.Fatalf("after stop: exited=%v err=%v", exited, err)
	}
	if _, err := os.Stat(filepath.Join(dir, store.RuntimeFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("runtime.json left after stop: %v", err)
	}
	if !strings.Contains(d.log.String(), "stop requested over the control socket") {
		t.Errorf("log:\n%s", d.log.String())
	}

	d = start(t, dir)
	code, out, _ = birdied(t, "stop", "--no-wait", "--json", "--data-dir", dir)
	var res struct {
		PID     int  `json:"pid"`
		Stopped bool `json:"stopped"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &res) != nil || res.PID != d.cmd.Process.Pid || res.Stopped {
		t.Fatalf("stop --no-wait: exit %d %s", code, out)
	}
	if _, exited := d.wait(10 * time.Second); !exited {
		t.Fatal("did not exit after stop --no-wait")
	}
}

// version --json 和 admin-header --json：桌面端解析它们，不靠人看的文字（§5.8）。
func TestJSONOutput(t *testing.T) {
	dir := shortDir(t)
	code, out, _ := birdied(t, "version", "--client", "--json")
	var v struct {
		Client struct {
			Version, APIVersion, Build string
		} `json:"client"`
		Server *api.ControlVersion `json:"server"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.Client.APIVersion != api.Version || v.Client.Build != api.BuildOfficial || v.Server != nil {
		t.Fatalf("version --client --json: %d %s", code, out)
	}
	code, out, _ = birdied(t, "version", "--json", "--data-dir", dir)
	var notRunning struct {
		ServerError string `json:"serverError"`
	}
	if code != 2 || json.Unmarshal([]byte(out), &notRunning) != nil || !strings.Contains(notRunning.ServerError, "not running") {
		t.Fatalf("version --json, not running: %d %s", code, out)
	}
	d := start(t, dir)
	code, out, _ = birdied(t, "version", "--json", "--data-dir", dir)
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil || v.Server == nil || v.Server.ProcessID != d.cmd.Process.Pid || v.Server.APIVersion != api.Version {
		t.Fatalf("version --json: %d %s", code, out)
	}
	code, out, _ = birdied(t, "admin-header", "add", "laptop", "--json", "--data-dir", dir)
	var sec api.AdminHeaderSecret
	if code != 0 || json.Unmarshal([]byte(out), &sec) != nil || sec.Name != "laptop" || len(sec.Value) < 16 {
		t.Fatalf("admin-header add --json: %d (output withheld: it holds the secret)", code)
	}
	code, out, _ = birdied(t, "admin-header", "list", "--json", "--data-dir", dir)
	var list []api.AdminHeader
	if code != 0 || json.Unmarshal([]byte(out), &list) != nil || len(list) != 1 || list[0].Name != "laptop" || strings.Contains(out, sec.Value) {
		t.Fatalf("admin-header list --json: %d", code)
	}
	code, out, _ = birdied(t, "admin-header", "rotate", "laptop", "--json", "--data-dir", dir)
	var rot api.AdminHeaderSecret
	if code != 0 || json.Unmarshal([]byte(out), &rot) != nil || rot.ID != sec.ID || rot.Value == sec.Value {
		t.Fatalf("admin-header rotate --json: %d", code)
	}
}
