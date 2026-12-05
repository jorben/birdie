# 桌面端技术验证原型（M1 W14）

验证 MyGo + Onevra 能否撑起 birdie 桌面端（D5）。数据都是假的，验证完可以整个目录删掉。结论见 [docs/m1/02-desktop-spike.md](../../docs/m1/02-desktop-spike.md)。

这是独立的 Go module，不在仓库的 `go.work` 里，命令都带 `GOWORK=off`。

| 页面 | 验证什么 |
| --- | --- |
| Providers | Onevra `Table`、中文文本、搜索框（输入法） |
| 用量 | `chart.StackedBar` |
| 设置 | `Settings` 组件 |
| 诊断 | 钥匙串读写、托盘图标、用户级服务（launchd / systemd `--user` / 任务计划）的安装和运行 |

```sh
cd spike/desktop
GOWORK=off go run .                    # 打开窗口
GOWORK=off go run . --selftest         # 不开窗口：检查钥匙串和用户级服务，输出 JSON
SPIKE_SHOTS=/tmp/shots GOWORK=off go test ./...   # 无窗口渲染每个页面（1x、2x、深色），存 PNG
```

用 `mygo-automation` 驱动真实窗口（需要和 `go.mod` 里 MyGo 相同版本的命令）：

```sh
GOWORK=off go build -tags e2e -o /tmp/spike .
MYGO_AUTOMATION=/tmp/spike.sock /tmp/spike &
mygo-automation open --socket /tmp/spike.sock
mygo-automation snapshot -i
mygo-automation screenshot /tmp/window.png
```

`.github/workflows/spike-desktop.yml` 在 macOS、Windows、Linux 上跑无窗口测试和自检，截图作为产物上传。
