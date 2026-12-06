package agentdecl

import (
	"fmt"
	"io"
	"os"

	"github.com/jorben/birdie/pkg/agentdecl"
)

// CheckFile 是 birdie-desktop --check-agent <文件>：给写声明的人校验一份声明（§7.2），打印解析出来的路径，
// 以及和确认框里一样的试写差异（用占位的地址、key 和模型，不改任何文件）。builtin 是内置声明，用来查
// id 和要写的键有没有冲突。
func CheckFile(env Env, path string, builtin [][]byte, w io.Writer) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d, err := agentdecl.Parse(b)
	if err != nil {
		return err
	}
	// 和加载时一样查冲突：放进一个只有它的临时目录
	dir, err := os.MkdirTemp("", "birdie-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(dir+string(os.PathSeparator)+d.ID+".agent.json", b, 0o600); err != nil {
		return err
	}
	agents, problems, err := Load(env, builtin, dir, nil)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		return problems[0].Err
	}
	a := agents[len(agents)-1]
	a.Confirmed = true
	files, err := a.Files(env)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "%s (%s): ok\nconnect: %s, protocol: %s, API key name: %s\nfiles:\n", d.Name, d.ID, d.Connect, d.Protocol, a.KeyName(""))
	for i, p := range files {
		fmt.Fprintf(w, "  %s (%s)\n", p, d.Files[i].Format)
	}
	v := Vars{Origin: "http://127.0.0.1:3525", APIKey: "bk-example-key-not-real-0000", Model: "provider/model",
		InstanceName: "local", Models: []Model{{ID: "provider/model", Name: "Example Model", Context: 128000, MaxOutput: 8192, Efforts: []string{"low", "high"}}}}
	changes, err := DryRun(env, a, v)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "\ndry run (address %s, model %s):\n%s", v.Origin, v.Model, FormatDiff(changes))
	if d.Connect == "launch" {
		cmd, err := RenderLaunch(d, v, files)
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "\nlaunch: %q\n", cmd)
	}
	return nil
}
