# 子系统：桌面端外壳

> 代码：`cmd/birdie-desktop`、`internal/desktop/app`、`internal/desktop/ui`、`internal/desktop/pages`、`internal/desktop/locales`、`internal/x/appdirs`，配置在仓库根的 `mygo.config.ts`。依据：[M2 计划](../m2/01-plan.md) §2、§4.1–§4.3，W1。

## 运行

```sh
go run ./cmd/birdie-desktop        # dev 构建：应用名 birdie Dev
go tool mygo dev                   # 同上，改了代码自动重启（要 Node.js 22.6 以上读 mygo.config.ts）
go tool mygo generate              # 改了 locales 下的 ARB 文件后重新生成 catalog_gen.go
go tool mygo i18n check            # 检查文案
```

`mygo` CLI 用 go.mod 的 `tool` 指令锁在和库相同的版本（v0.11.1），不用另装。它带进 go.mod 的模块（`go.digitalxero.dev/rpm`、`golang.org/x/crypto` 等）只是工具的依赖，不链接进桌面端或 `birdied`，所以不登记在 `internal/deptest` 的 `thirdParty` 里。

## 正式版和 dev 构建

按 `mygo.IsDev()` 区分（`mygo build` 编出的是正式版，`go run`、`go build`、`go test`、`mygo dev` 是 dev 构建，`MYGO_ENV=production` 让任何构建按正式版运行）。`app.IdentityFor` 给出两套身份，每一项都不同：

| 项 | 正式版 | dev 构建 | 用在 |
| --- | --- | --- | --- |
| 应用名 | `birdie` | `birdie Dev` | 单实例锁（MyGo 按应用名区分）、窗口标题、托盘 |
| bundle id | `io.github.jorben.birdie` | `io.github.jorben.birdie.dev` | 钥匙串的 service（W3） |
| 服务名 | `….birdie.daemon` | `….birdie.dev.daemon` | 本地 Daemon（W4） |
| 默认端口 | 3525 / 3526 | 3535 / 3536 | 本地 Daemon（W4） |
| API Key 名的后缀 | 无 | `-dev` | Agent 接入（W7） |
| 数据目录 | `birdie-desktop` | `birdie-desktop-dev` | 见下 |

`go run` 没有配置，`Run` 用 `App.SetName` 设成和 `mygo dev` 一样的名字，版本设成 `0.0.0-dev`。

## 目录

`internal/x/appdirs` 同时算出 Daemon 的默认数据目录和桌面端的目录（Daemon 的 `config.DefaultDataDir` 也改为调用它），一条测试在三个平台、各种环境变量组合下确认：桌面端（正式版和 dev 构建）的每个目录都不等于、也不在 Daemon 的数据目录（`birdie`、`birdie-dev`）里，反过来也不包含它（M2 计划 §4.3）。

| 平台 | 配置和状态 | `bin/`、`logs/` |
| --- | --- | --- |
| macOS | `~/Library/Application Support/birdie-desktop` | 在它下面 |
| Linux | `$XDG_CONFIG_HOME/birdie-desktop`（未设置时 `~/.config/birdie-desktop`） | 在它下面 |
| Windows | `%APPDATA%\birdie-desktop` | `%LOCALAPPDATA%\birdie-desktop` |

启动时用 `App.SetPath` 把 MyGo 的 `PathUserData` 和 `PathLogs` 指到这里：MyGo 的 `crash.log`、窗口位置（`window-state.json`）、语言的选择（Windows、Linux 上的 `locale` 文件）都落在桌面端自己的目录。

| 文件 | 内容 |
| --- | --- |
| `prefs.json`（0600） | 主题（`system`/`light`/`dark`）、上次打开的页面。读不出来时用默认值并记日志，用户再改一次就写回一份好的（偏好坏了不影响别的东西）。语言不在这里：`App.SetLocale` 自己记住（macOS 在应用的 defaults 里） |
| `logs/desktop.log` | `log/slog` 的文本日志，5 MB 轮转、留 3 份（`internal/x/rotate`）；dev 构建同时写到标准错误 |

## 窗口、单实例、托盘

- **单实例**：`RequestSingleInstanceLock` 失败时把命令行交给已经在运行的那个，自己退出（退出码 0）；那个在 `OnSecondInstance` 里把窗口带到前面（显示、从最小化还原、聚焦）。macOS 上点 Dock 图标时窗口都藏起来了，`OnActivate` 同样把它带回来。
- **托盘**：菜单第一行是本地 Daemon 的状态（运行中和地址 / 没在运行 / 还没安装，只读），然后是“打开 birdie”、“检查更新…”（W11）和“退出 birdie”，跟着语言变（`OnLocaleChanged` 换菜单）；Windows 上左键单击图标也打开窗口。退出桌面端不影响本地 Daemon。图标是 32×32 的模板图，和应用图标同一只鸟（`ui.Mark`，见 [release.md](release.md)）。
- **关闭窗口**：有托盘时只是隐藏；没有托盘时关掉，最后一个窗口关掉应用就退出。正在退出时（托盘的“退出”、Cmd+Q、SIGTERM、注销）关闭不拦（`OnBeforeQuit` 到 `OnQuitCanceled` 之间）。
- **有没有托盘**：macOS、Windows 总有。Linux 上 GNOME 默认没有托盘宿主，`NewTray` 照样成功（libayatana-appindicator 退回到 GtkStatusIcon），但用户看不见图标。所以先问会话总线 `org.kde.StatusNotifierWatcher` 有没有主人：MyGo 自己的检测不公开，桌面端不为此引入 D-Bus 库，调用 `gdbus`（GLib 自带）或 `dbus-send`；两个都没有、问不出结果、或者 `NewTray` 失败（没有 libayatana-appindicator3）时，都按没有托盘处理。

## 把各层接起来（`app/controller.go`）

`controller` 实现 `pages.Backend`、`pages.LocalDaemon`、`pages.Installer`：

- 启动时打开 `instances.json`、钥匙串（或文件兜底）、`daemonctl.Local`（服务名、默认端口来自身份，二进制来自资源目录的 `bin/`，`go run` 时用 `BIRDIE_DESKTOP_BIRDIED` 指定）、Agent 管理（`localhost.Service`，禁区里有 birdie 的两个数据目录；`BIRDIE_AGENT_HOME` 把 Agent 的根目录指到沙箱）。已经登记了本地实例就连上它（地址每次从 `runtime.json` 读，401 时经控制 socket 换一组）。
- SSE 事件转给 `Shell.OnEvent`；`config.changed`、`resync` 之后在后台重新生成已接入的 Agent 的模型列表（§7.3）。地址变了不自动改，Agents 页提示后由用户点。
- 每 30 秒探测一次本地 Daemon（§5.4）：服务装没装、在不在运行、地址、版本、安装包里有没有新的、自定义构建、服务定义是不是旧的（旧的就重写）。结果更新设置页和托盘菜单；**本地 Daemon 意外停止**（桌面端自己停、重启、升级、卸载期间不算）和**有新版本**时发系统通知（W10）。
- 安装（§5.3）、启动、重启、升级（先等进行中的请求最多 60 秒）、改出站代理（写进 `prefs.json` 和服务定义，重启）、看日志、卸载（§5.6：先断开并还原所有 Agent、吊销 key，再删服务和 `bin/`，按选择保留 Daemon 的数据，删钥匙串条目和实例登记，回到向导）。

**`birdie-desktop --uninstall-cleanup`**（W10，§5.6）：不开界面执行同一套卸载，保留 Daemon 的数据目录、不询问；Agent 还原失败时停下，不删服务。Windows 的卸载程序在删文件前调用它（`packaging/windows/installer.nsh`，见 [release.md](release.md)）。

**自动更新**（W11）：MyGo 的更新插件（原生界面的窗口），设置页“接收预发布版本”和“检查更新…”，见 [release.md](release.md)。

## 界面

- **`desktop/ui`** 是唯一 import Onevra 的包（`internal/deptest` 守住）。W1 有：主题、页面骨架（可滚动、给标题栏留出空间）、标题和正文、侧边栏导航、分段选择、带侧边栏的主窗口（Onevra 的 `sidebar.Shell`），以及无窗口测试用的 `Preview`（`sidebar.Shell` 要真实的窗口，`ui.Tester` 里建不了，`Preview` 画同样的左右布局）。可点击的元素把 key 设在外层容器上（W14 发现第 4 条）。图标用具名的变量（`IconAgents` 等），页面不碰图标库。
- **`pages.Shell`** 是窗口的内容：侧边栏九项（M2 计划 §6.1 的顺序）和当前页。设置页现在只有桌面端自己的部分：主题（跟随系统 / 浅色 / 深色）、语言（跟随系统 / 各语言的自称）、版本；其余页面是占位，W5、W6、W9 实现。改主题、语言、页面经回调交给 `app`，测试里换成假的。
- **文案**：`internal/desktop/locales` 下的 `en.json`（源语言，带描述）和 `zh-Hans.json`，`mygo generate` 生成 `catalog_gen.go`（提交进仓库）。页面按这一帧的语言取（`locales.In(c.Locale())`），切换语言时下一帧就是新的语言；`mygo.App.SetLocale` 通知所有窗口重画。语言列表来自 `App.Languages()`，也就是 ARB 文件：加一种语言只是加一个文件。
- **兜底字体**：Linux 上 `fc-list :lang=zh` 没有结果时，注册内嵌的 Noto Sans SC 子集（GB 2312 一级汉字加文案里的字，约 800 KB，[../../internal/desktop/ui/fonts/README.md](../../internal/desktop/ui/fonts/README.md)）。注册的字体进入 fontconfig 的应用字体，缺字形时由它补上，不用改主题的字体族。macOS 和 Windows 不注册。

## 后台更新到界面刷新的延迟

M2 计划 §4.1 要求先量。`test/manual/refresh-latency` 走一遍和桌面端相同的路径：真实的 `birdied`，`pkg/client` 订阅 SSE，收到 `config.changed` 后 `mygo.RunOnMain` 改状态、`Invalidate`，窗口重建这一帧时记时间；触发方每次 `PUT /settings`。

2026-12-07，macOS（arm64）真实窗口，每段 15–20 个样本，毫秒（最小 / 中位 / p90 / 最大）：

| 场景 | 写请求 → SSE 事件 | 事件 → 界面这一帧 | 合计 |
| --- | --- | --- | --- |
| 窗口在前台 | 7.8 / 11.8 / 13.5 / 13.9 | 0.1 / 0.4 / 0.5 / 0.5 | 8.3 / 12.2 / 13.8 / 14.4 |
| 别的应用在前台 | 6.8 / 11.2 / 12.8 / 13.6 | 0.2 / 0.4 / 0.4 / 0.6 | 7.0 / 11.6 / 13.2 / 14.0 |
| 别的应用在前台，先闲置 40 秒，每 2 秒触发一次 | 10.0 / 12.5 / 13.3 / 13.5 | 0.2 / 0.3 / 0.4 / 0.6 | 10.5 / 12.7 / 13.6 / 13.8 |
| 最小化后还原 | 10.0 / 11.7 / 12.6 / 14.4 | 0.3 / 0.3 / 0.4 / 0.4 | 10.4 / 12.2 / 13.0 / 14.8 |

结论：界面这一侧不到 1 毫秒，窗口不在前台、闲置之后也一样，W14 观察到的“过几秒才显示”没有复现。那次显示的是钥匙串检查的结果，慢的可能是检查本身，没有再追。页面照 `RunOnMain` + `Invalidate` 的做法写即可。没有覆盖的：窗口被别的窗口完全遮住时（测量时 Finder 在前台，但不保证遮住了窗口）；Windows、Linux 的真实窗口（W12）。量的是这一帧开始构建的时间，不是画到屏幕上的时间。

## 测试

| 测试 | 内容 |
| --- | --- |
| `internal/x/appdirs` | 三个平台的目录；桌面端的目录不落进 Daemon 的数据目录，dev 构建和正式版互不重叠；`Overlaps` 不分大小写的平台 |
| `internal/desktop/app` | 两套身份每一项都不同；**单实例锁**：子进程跑 MyGo 真实的 `RequestSingleInstanceLock`，同名的第二个拿不到锁，另一个名字拿得到（名字加了测试专用的后缀，不会碰到本机运行的 birdie）；`prefs.json` 的读写、权限、坏文件；关闭窗口时隐藏还是关掉；`NameHasOwner` 的两种输出；托盘图标 |
| `internal/desktop/pages` | `ui.Tester` 无窗口渲染：中文、英文 × 1x、2x × 浅色、深色，侧边栏、占位页面、设置页都在，截图存进 `BIRDIE_DESKTOP_SHOTS`（CI 产物 `desktop-shots-<os>`）；点侧边栏切页；设置页切换语言后整个窗口换成那种语言，“跟随系统”是 `""`；切换明暗；伪语言 `en-XA` 下每一页的文字都经过文案函数 |
| `internal/desktop/ui` | 兜底字体覆盖中文文案里的每个字；没有中文字体的 Linux 上注册兜底字体后中文画得出来（CI 的 Linux job 在装 `fonts-noto-cjk` 之前单独跑这一条） |
| `internal/desktop/locales` | 每种语言都翻译了全部文案；生成的函数能用 |
| CI（Linux） | `mygo i18n check`；`mygo generate` 之后 `catalog_gen.go` 没有变化；`mygo vet` |

**真实窗口**（macOS，`go build -tags e2e` 加 `mygo-automation`，见 `cmd/birdie-desktop/automation_e2e.go`；mygo-automation 要和 go.mod 里的 MyGo 同版本：`go build github.com/egoist/mygo/plugins/automation/cmd/mygo-automation`）：

- 读元素树、切到设置页、截图；
- 菜单“文件 → 关闭窗口”后窗口隐藏、进程还在，再启动一次：第二个进程退出码 0，窗口回到前台；
- `MYGO_ENV=production` 的正式版身份和 dev 构建同时运行，各自的标题、数据目录、日志；
- SIGTERM 时有托盘也正常退出（日志里有 `quit`）；
- `MYGO_LOCALE=ar-XB` 时整个窗口从右到左镜像（`ui.Tester` 的 `SetDirection` 没有镜像这个布局，所以只在真实窗口里看）。

没有做的：Windows、Linux 的真实窗口和托盘，GNOME 上没有托盘宿主时关闭即退出（W12）；Linux 上中英文混排没对齐（W14 末节）：在没有中文字体、用兜底字体的容器里渲染时同样能看到含中文的行更高，按计划在真实的 Linux 桌面上确认后再统一字体族和行高。
