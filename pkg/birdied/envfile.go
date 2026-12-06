package birdied

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"
)

// proxyEnv 是 --env-file 能设置的变量：出站代理（D13，docs/m2/01-plan.md §5.7）。
var proxyEnv = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"}

// applyEnvFile 读 serve 的 --env-file（每行 KEY=value，# 开头是注释），把其中的代理变量设进本进程的
// 环境，在其他任何东西读环境变量之前。Windows 的任务计划没法给任务设环境变量，桌面端把出站代理写进
// 这个文件（launchd、systemd 直接写在服务定义里）。Daemon 仍然只认环境变量（D13）：文件只是把它们带进来。
// 别的变量一律拒绝，免得它变成一个改任意环境的后门。
func applyEnvFile(args []string) error {
	path := ""
	for i, a := range args {
		switch {
		case a == "--env-file" || a == "-env-file":
			if i+1 < len(args) {
				path = args[i+1]
			}
		case strings.HasPrefix(a, "--env-file="), strings.HasPrefix(a, "-env-file="):
			path = a[strings.Index(a, "=")+1:]
		}
	}
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("--env-file: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k = strings.TrimSpace(k)
		if !ok || !slices.Contains(proxyEnv, k) {
			return fmt.Errorf("--env-file %s line %d: only %s may be set", path, n, strings.Join(proxyEnv[:4], ", "))
		}
		if err := os.Setenv(k, strings.TrimSpace(v)); err != nil {
			return err
		}
	}
	return sc.Err()
}
