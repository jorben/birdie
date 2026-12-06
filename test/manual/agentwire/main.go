// Command agentwire 是只在开发时用的小工具（docs/m2/01-plan.md §9 的“真实 Agent”一行）：调用
// internal/desktop/localhost，用内置声明把本机（容器里）的 Agent 接到一个 birdied 上、断开，和桌面端
// 走的是同一套代码。用来在容器里验证 4 个真实的 Agent 接入后能完成任务、断开后配置按 §7.1 还原。
//
//	BIRDIE_ADMIN_URL=http://127.0.0.1:3526 BIRDIE_ADMIN_HEADER='X-Birdie-Admin-Key: …' \
//	  agentwire connect <agent id> <model>      接入，launch 方式的 Agent 打印启动命令
//	agentwire model <agent id> <model>         换模型
//	agentwire status <agent id>                漂移和最近一次请求
//	agentwire disconnect <agent id>            断开
//
// 状态在 $HOME/.agentwire（相当于桌面端数据目录的 agents/）。管理 header 只从环境变量读，不上命令行。
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jorben/birdie/internal/desktop/agentdecl"
	"github.com/jorben/birdie/internal/desktop/agents"
	"github.com/jorben/birdie/internal/desktop/localhost"
	"github.com/jorben/birdie/pkg/client"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: agentwire connect|model|status|disconnect <agent id> [model]")
		os.Exit(64)
	}
	cmd, id := os.Args[1], os.Args[2]
	name, value, ok := strings.Cut(os.Getenv("BIRDIE_ADMIN_HEADER"), ":")
	url := os.Getenv("BIRDIE_ADMIN_URL")
	if !ok || url == "" {
		fail(fmt.Errorf("set BIRDIE_ADMIN_URL and BIRDIE_ADMIN_HEADER"))
	}
	cl := client.New(url, strings.TrimSpace(name), strings.TrimSpace(value))
	env := agentdecl.SystemEnv()
	list, problems, err := agentdecl.Load(env, agents.Builtin(), "", nil)
	if err != nil {
		fail(err)
	}
	for _, p := range problems {
		fmt.Fprintln(os.Stderr, "skipped:", p)
	}
	var a *agentdecl.Agent
	for _, x := range list {
		if x.ID() == id {
			a = x
		}
	}
	if a == nil {
		fail(fmt.Errorf("no built-in agent %q", id))
	}
	m := localhost.New(env, filepath.Join(env.Home, ".agentwire"))
	m.InstanceID, m.InstanceName = "in_container", "container"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	switch cmd {
	case "connect", "model":
		if len(os.Args) != 4 {
			fail(fmt.Errorf("%s needs a model", cmd))
		}
		var res localhost.Result
		if cmd == "connect" {
			res, err = m.Connect(ctx, cl, a, os.Args[3])
		} else {
			res, err = m.ChangeModel(ctx, cl, a, os.Args[3])
		}
		if err != nil {
			fail(err)
		}
		fmt.Printf("%s: %s to %s (notice %q)\n", id, cmd, os.Args[3], res.Notice)
		if res.Launch != nil {
			fmt.Println("launch:", localhost.LaunchLine(res.Launch, m.EnvFile(a), "posix"))
		}
	case "status":
		info, err := cl.Info(ctx)
		if err != nil {
			fail(err)
		}
		models, _ := cl.Models(ctx)
		keys, _ := cl.Keys(ctx)
		st := m.Check(a, true, &info, models, keys)
		fmt.Printf("%s: connected=%v model=%s drift=%q keys=%v modelMissing=%v lastUsedAt=%v\n", id, st.Connected, st.Model, st.Drift, st.Keys, st.ModelMissing, st.LastUsedAt)
	case "disconnect":
		res, err := m.Disconnect(ctx, cl, a)
		if err != nil {
			fail(err)
		}
		fmt.Printf("%s: disconnected, exact restore=%v, key not revoked=%q\n", id, res.Restored, res.KeyNotRevoked)
	default:
		fail(fmt.Errorf("unknown command %q", cmd))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "agentwire:", err)
	os.Exit(1)
}
