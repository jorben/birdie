// Ported from magpie (https://github.com/yetone/magpie, MIT License,
// Copyright (c) 2026 yetone). See THIRD_PARTY_NOTICES.
//
// birdie 只保留了 magpie testenv 的核心：把 HOME、USERPROFILE、XDG 目录和
// Windows 的 APPDATA / LOCALAPPDATA 都指向一个新的临时目录，并清掉代理变量。
// Agent 配置目录的隔离（agentenv）、钥匙串替身和 CLI 替身留到 M2 桌面端再加。

// Package testenv gives a package's tests a home of their own, on every OS,
// so that no test reads or writes the files of the user running it. Setting
// HOME alone isn't that: on Windows Go reads the home from USERPROFILE. A
// package uses it from its TestMain:
//
//	func TestMain(m *testing.M) { testenv.Main(m) }
//
// Only tests import it.
package testenv

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// prefix starts the temporary home's name; Run removes only a folder
	// so named.
	prefix = "birdie-test-home-"
	// Marker holds the temporary home in the environment. A test binary
	// started again by one of its own tests inherits it and keeps the
	// environment that test gave it instead of isolating again.
	Marker = "BIRDIE_TEST_SANDBOX"
)

// folderVars are the variables Isolate points into the temporary home.
var folderVars = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "APPDATA", "LOCALAPPDATA"}

// proxyVars are the machine's proxy variables. net/http reads them once per
// process, so a test binary that lets them stand freezes the machine's
// proxy into its first request.
var proxyVars = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"}

// birdieVars are birdied's own settings: a developer's shell may set them,
// and a test must not pick up their data directory.
var birdieVars = []string{"BIRDIE_LISTEN", "BIRDIE_ADMIN_LISTEN", "BIRDIE_DATA_DIR", "BIRDIE_CACHE_DIR", "BIRDIE_CONTROL_SOCKET", "BIRDIE_PUBLIC_URL", "BIRDIE_ADMIN_HEADER", "BIRDIE_TRUSTED_PLUGINS", "BIRDIE_LOG_LEVEL", "BIRDIE_LOG_FILE", "BIRDIE_SHUTDOWN_TIMEOUT", "BIRDIE_CATALOG_URL", "BIRDIE_FIRST_BYTE_TIMEOUT"}

// Main runs the package's tests in a home of their own and exits with
// their code.
func Main(m *testing.M) { os.Exit(Run(m)) }

// M is what Run runs: a *testing.M, or a wrapper that does more set-up
// inside the isolated home before calling it.
type M interface{ Run() int }

// Run isolates, runs the tests and removes the temporary home, and gives
// the code to exit with. It runs no test when the home can't be made safe.
func Run(m M) int {
	if home := os.Getenv(Marker); home != "" {
		// started again by one of the tests: keep what it set up
		return m.Run()
	}
	home, err := Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "testenv:", err)
		return 1
	}
	defer remove(home)
	return m.Run()
}

// Isolate points the home and the config, cache and data folders into a
// new temporary folder, clears the proxy and birdied variables, and gives
// the folder. It fails when Go would still resolve any of them outside it.
func Isolate() (string, error) {
	home, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", err
	}
	// macOS 的临时目录在 /var 下，而 /var 是 /private/var 的链接：统一用解析后的路径
	if r, err := filepath.EvalSymlinks(home); err == nil {
		home = r
	}
	for k, v := range map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_CACHE_HOME":  filepath.Join(home, ".cache"),
		"XDG_DATA_HOME":   filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME":  filepath.Join(home, ".local", "state"),
		"XDG_RUNTIME_DIR": filepath.Join(home, "run"),
		"APPDATA":         filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":    filepath.Join(home, "AppData", "Local"),
		Marker:            home,
	} {
		if err := os.Setenv(k, v); err != nil {
			return "", err
		}
	}
	for _, k := range append(append([]string{}, proxyVars...), birdieVars...) {
		if err := os.Unsetenv(k); err != nil {
			return "", err
		}
	}
	if err := check(home); err != nil {
		remove(home)
		return "", err
	}
	return home, nil
}

// check makes sure Go resolves the home and config folders inside home.
func check(home string) error {
	for _, f := range []func() (string, error){os.UserHomeDir, os.UserConfigDir, os.UserCacheDir} {
		d, err := f()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(d, home) {
			return fmt.Errorf("%s still resolves outside the test home %s", d, home)
		}
	}
	return nil
}

// remove deletes the temporary home, only if it is one Isolate made.
func remove(home string) {
	if !strings.HasPrefix(filepath.Base(home), prefix) {
		return
	}
	_ = os.RemoveAll(home)
}

// Home is the temporary home of the running tests.
func Home() string { return os.Getenv(Marker) }

// FolderVars lists the variables Isolate points into the temporary home.
func FolderVars() []string { return append([]string{}, folderVars...) }
