package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

// 桌面集成的检查。每个函数返回一行人能读的结论，不 panic。

const serviceLabel = "io.github.jorben.birdie.spike.probe"

func probeKeychain() string {
	secrets := mygo.Secrets.Service("io.github.jorben.birdie.spike")
	key := "probe-" + randHex(4)
	want := []byte("测试凭证-" + randHex(8))
	if err := secrets.Set(key, want); err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return "不支持：系统没有可用的凭证存储（" + err.Error() + "）"
		}
		return "失败：写入 " + err.Error()
	}
	got, err := secrets.Get(key)
	if err != nil {
		_ = secrets.Delete(key)
		return "失败：读回 " + err.Error()
	}
	if !bytes.Equal(got, want) {
		_ = secrets.Delete(key)
		return "失败：读回的内容不一致"
	}
	if err := secrets.Delete(key); err != nil {
		return "失败：删除 " + err.Error()
	}
	if _, err := secrets.Get(key); !errors.Is(err, mygo.ErrSecretNotFound) {
		return fmt.Sprintf("失败：删除后仍能读到（%v）", err)
	}
	return "通过：写入、读回、删除都成功"
}

// probeService 安装一个一次性的用户级服务，让它运行本程序的 --probe-run，
// 看到它写出的文件就算通过，最后卸载。
func probeService() string {
	exe, err := os.Executable()
	if err != nil {
		return "失败：" + err.Error()
	}
	dir, err := os.MkdirTemp("", "birdie-spike-")
	if err != nil {
		return "失败：" + err.Error()
	}
	defer os.RemoveAll(dir)
	out := filepath.Join(dir, "ran.txt")
	cleanup, err := installService(exe, out)
	defer func() {
		if cleanup != nil {
			if cerr := cleanup(); cerr != nil {
				fmt.Fprintln(os.Stderr, "卸载测试服务失败：", cerr)
			}
		}
	}()
	if err != nil {
		return "失败：安装 " + err.Error()
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(out); err == nil && len(b) > 0 {
			return "通过：服务已运行（" + serviceKind + "），并已卸载"
		}
		time.Sleep(200 * time.Millisecond)
	}
	return "失败：服务安装成功，但 20 秒内没有运行（" + serviceKind + "）"
}

// probeRun 是测试服务实际执行的内容：写一个文件证明自己运行过。
func probeRun(out string) int {
	if err := os.WriteFile(out, []byte(time.Now().Format(time.RFC3339)), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
