package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const serviceKind = "launchd 用户代理"

func installService(exe, out string) (func() error, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist")
	body := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array><string>%s</string><string>--probe-run</string><string>%s</string></array>
  <key>RunAtLoad</key><true/>
</dict>
</plist>
`, serviceLabel, xmlEscape(exe), xmlEscape(out))
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(plist, []byte(body), 0o644); err != nil {
		return nil, err
	}
	domain := fmt.Sprintf("gui/%d", os.Getuid())
	cleanup := func() error {
		_ = exec.Command("launchctl", "bootout", domain+"/"+serviceLabel).Run()
		return os.Remove(plist)
	}
	// 上次异常退出可能留下同名服务
	_ = exec.Command("launchctl", "bootout", domain+"/"+serviceLabel).Run()
	if b, err := exec.Command("launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		return cleanup, fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return cleanup, nil
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
