# W14 桌面端技术验证：结论

> 日期：2026-12-06。原型在 `spike/desktop/`，CI 在 `.github/workflows/spike-desktop.yml`；两者都在 M2 的 W1 删除，代码留在提交 `652c774` 里（`git show 652c774:spike/desktop/README.md`），用户级服务的三种实现是 W4 的参照。版本：MyGo `v0.11.1`、Onevra `source/v0.2026.19`、Go `1.27.3`。
> 对应计划 §11 的 W14：macOS、Windows、Linux 各跑一遍，渲染、中文输入法、高 DPI、钥匙串、托盘、服务安装每一项都要有明确结论。

## 结论

**D5（MyGo + Onevra）可以保留，M2 可以按计划开工。** 没有发现推翻选型的问题。要求的各项里，自动化能覆盖的部分在三个平台上都通过了；有三项必须有人在真实桌面上看一眼（真实输入法、Windows 和 Linux 的托盘、Windows 和 Linux 的真实窗口），列在最后，它们不阻塞 M2 开工，但要在 M2 的“Windows 和 Linux 实机检查”里补上。

## 各项结果

“无窗口”指用 MyGo 的 `ui.Tester` 渲染和操作界面（不开窗口，用 MyGo 自己的绘制，输出 PNG）；“真实窗口”指在桌面上打开窗口，用 `mygo-automation` 读元素树、操作、截图。

| 项 | macOS | Windows | Linux | 说明 |
| --- | --- | --- | --- | --- |
| 侧边栏外壳、表格、图表、设置页渲染 | ✅ 真实窗口 + 无窗口 | ✅ 无窗口（CI） | ⚠️ 无窗口（CI）：缺 CJK 字体时中文空白；装上后能显示，但中英混排没对齐 | 1x、2x、浅色、深色共 16 张截图，CI 产物 `shots-*` |
| 中文显示 | ✅ | ✅ | ⚠️ 没有 CJK 字体时**整段空白**；装上 Noto CJK 后正常显示 | 见“发现”第 1 条 |
| 中文输入法 | ⚠️ 只验证了组字逻辑 | ⚠️ 同左 | ⚠️ 同左 | 无窗口测试用 `Tester.Compose` 模拟预编辑文本，再提交“深度”，过滤结果正确（三个平台都通过）；真实窗口里 `fill` 能输入中文。**系统输入法（拼音候选框的位置、上屏）没有人工验证** |
| 高 DPI | ✅ 2x 无窗口 | ✅ 2x 无窗口 | ✅ 2x 无窗口 | 2x 截图是 2000×1400，文字和图标清晰。真实窗口里的缩放没有单独检查 |
| 钥匙串读写 | ✅ 自检 + 真实窗口 | ✅ 自检（Credential Manager，CI） | ⚠️ CI runner 没有 libsecret，返回“不支持” | 写入、读回、删除、删除后确认读不到。Linux 桌面一般有 GNOME Keyring / KWallet，但需要 `libsecret-1.so.0`，没有时 MyGo 返回 `errors.ErrUnsupported` |
| 托盘 | ✅ 真实窗口里 `NewTray` 成功 | ❓ 没测 | ❓ 没测 | macOS 只确认 API 调用成功，没有截到菜单栏；Windows、Linux 的 CI runner 没有桌面会话 |
| 用户级服务的安装和运行 | ✅ launchd 用户代理（本机 + CI） | ✅ 任务计划（CI） | ✅ systemd `--user`（CI） | 安装一次性的测试服务，确认它运行（写出文件）后卸载，没有留下残余 |
| 纯 Go 交叉编译 | ✅ | ✅ | ✅ | `CGO_ENABLED=0` 从任意平台编出三个平台的二进制 |
| 单实例、窗口状态 | ✅ | — | — | `RequestSingleInstanceLock` 正常；其他平台没有专门测 |

## 发现

1. **Linux 没有 CJK 字体时，中文是空白，而不是方框。** Ubuntu runner 默认没有 CJK 字体，表格里的中文整段消失，用户很难看出是字体问题。应对：
   - M2 的 Linux 包（`.deb` / `.rpm`）把 `fonts-noto-cjk`（或发行版对应的包）列为推荐依赖，安装脚本里检查；
   - 启动时检测系统能否找到中文字形，找不到时用 MyGo 的 `ui.RegisterFont` 注册一个内嵌的子集字体兜底（MyGo 的字体族列表会先用应用注册的字体补缺字形）。是否内嵌、内嵌多大，M2 再定；
   - CI 里装上 `fonts-noto-cjk` 后重新渲染的结果见本文末尾。
2. **Linux 运行时依赖**：MyGo 的原生 UI 在 Linux 上依赖系统的 GTK 3（文字排版用 Pango），钥匙串依赖 libsecret。Linux 包要把它们列为依赖。
3. **Onevra 的 `Settings` 组件自带英文文案**（“Settings”、“Search settings…”），要通过 Onevra 的本地化接口提供中文，不是改调用方的字符串就够了。`desktop/ui` 封装层统一处理。
4. **API 的坑**：MyGo 的 `Key()` 必须在读取元素状态之前调用；对 `TextBox` 或 `Button(...).Key(...).Clicked()` 这样写会 panic。`desktop/ui` 封装层里统一把 key 设在外层容器上。
5. **后台 goroutine 更新界面**：用 `mygo.RunOnMain` 写状态再 `Invalidate`。真实窗口里，钥匙串检查的结果过了几秒才显示出来（窗口不在前台时），原因没有深究；M2 做 SSE 推送时要专门验证界面刷新的及时性。
6. **测试能力超出预期**：`ui.Tester` 能在没有显示器的 CI 上渲染出图片、模拟点击、键盘、输入法组字和缩放；`mygo-automation` 能驱动真实窗口（元素树里中文标签都能读到）。M2 的界面测试可以完全照这个做，三个平台都在 CI 上跑。
7. **Windows 任务计划**：原型用 `schtasks /SC ONCE` 加 `/Run`，路径里有空格时转义很麻烦，原型直接拒绝这种路径。M2 的 `daemonctl` 应改用任务计划的 XML 定义（`schtasks /Create /XML`）或 COM 接口，并用“登录时运行”的触发器，而不是一次性的。
8. **体积**：macOS arm64 上原型二进制 18.7 MB，去掉符号表（`-trimpath -ldflags="-s -w"`）后 12.9 MB，其中包括 Onevra 的 lucide 图标表（单个源文件 1.2 MB）。M2 打包时再看要不要裁剪。

## 需要人工补的检查（M2 的“Windows 和 Linux 实机检查”）

| 检查 | 怎么做 |
| --- | --- |
| 系统输入法 | 三个平台各打开原型（`GOWORK=off go run .`），在 Providers 的搜索框和设置页的“设备名”里用拼音输入法输入中文：候选框是否跟着光标、上屏是否正确、组字时按退格和回车是否正常 |
| Windows、Linux 的托盘 | 在诊断页点“托盘图标 → 运行”，看通知区域 / 系统托盘里是否出现图标，点击是否能把窗口带到前面。Linux 上 GNOME 默认不显示托盘，需要 AppIndicator 扩展，这一点要写进文档 |
| Windows、Linux 的真实窗口 | 窗口外壳（Windows 11 的 Mica 和自绘标题栏按钮、Linux 的原生标题栏）、高分屏缩放（Windows 150%、Linux 2x）下的清晰度 |
| Linux 桌面的钥匙串 | 在装有 GNOME Keyring 或 KWallet 的桌面上跑 `--selftest` |

## CJK 字体回退的验证

CI 在 Ubuntu runner 上装上 `fonts-noto-cjk`（`fc-match 'sans-serif:lang=zh-cn'` 指向 Noto Sans CJK）后重新渲染：**中文正常显示**，说明系统字体回退生效，第 1 条的空白确实只是缺字体。截图在 CI 产物 `shots-ubuntu-latest/cjk/`。

新的问题：**中英文混排时垂直方向没对齐**。同一张表里，含中文的单元格（“DeepSeek 深度求索”“Kimi（月之暗面）”）比纯英文的单元格低约 4 px，搜索框的中文占位文字也偏下。推测是 Noto CJK 的行高和上下边距比拉丁字体大，Pango 按回退字体的度量排了这一行。macOS（苹方）和 Windows（微软雅黑）上没有这个现象。应对：

- M2 先在真实的 Linux 桌面上确认（runner 是无窗口渲染，和真实窗口用的可能不是同一条排版路径）；
- 如果确实存在，在 `desktop/ui` 封装层统一给文本指定字体族（例如 `Noto Sans, Noto Sans CJK SC`）和固定行高，或者向 MyGo 报告问题。
