package main

import (
	"fmt"
	"os/exec"
	"strings"
)

const serviceKind = "Windows 任务计划"

func installService(exe, out string) (func() error, error) {
	if strings.ContainsAny(exe+out, " \"") {
		// /TR 的引号转义和 Go 的参数转义叠在一起容易出错，原型只处理没有空格的路径；M2 改用任务计划的 COM 接口或 XML 定义
		return nil, fmt.Errorf("路径里有空格或引号，原型不处理：%s", exe)
	}
	name := `\birdie-spike\probe`
	run := func(args ...string) error {
		b, err := exec.Command("schtasks", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("schtasks %s: %v: %s", args[0], err, strings.TrimSpace(string(b)))
		}
		return nil
	}
	cleanup := func() error { return run("/Delete", "/TN", name, "/F") }
	if err := run("/Create", "/TN", name, "/TR", exe+" --probe-run "+out, "/SC", "ONCE", "/ST", "23:59", "/F"); err != nil {
		return nil, err
	}
	if err := run("/Run", "/TN", name); err != nil {
		return cleanup, err
	}
	return cleanup, nil
}
