package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const serviceKind = "systemd --user"

func installService(exe, out string) (func() error, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return nil, err
	}
	name := serviceLabel + ".service"
	unit := filepath.Join(base, "systemd", "user", name)
	body := fmt.Sprintf("[Unit]\nDescription=birdie spike probe\n\n[Service]\nType=oneshot\nExecStart=%q --probe-run %q\n", exe, out)
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(unit, []byte(body), 0o644); err != nil {
		return nil, err
	}
	run := func(args ...string) error {
		b, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("systemctl --user %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(b)))
		}
		return nil
	}
	cleanup := func() error {
		_ = run("stop", name)
		err := os.Remove(unit)
		_ = run("daemon-reload")
		return err
	}
	if err := run("daemon-reload"); err != nil {
		return cleanup, err
	}
	if err := run("start", name); err != nil {
		return cleanup, err
	}
	return cleanup, nil
}
