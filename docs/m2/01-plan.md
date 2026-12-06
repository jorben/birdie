# M2 实施计划：桌面端 + 本地 Daemon

> 状态：已评审（2026-12-06），第二轮评审（2026-12-07）的修正已合入，可以开工。评审确认的事项汇总在 §11。
> 依据：[../architecture.md](../architecture.md)（决策编号 D1–D37 同该文 §0）、[../desktop-ui.md](../desktop-ui.md)、[../magpie/10-migration-notes.md](../magpie/10-migration-notes.md) §4（桌面端的迁移清单）、M1 的结论：[桌面端技术验证](../m1/02-desktop-spike.md)、[验收笔记](../m1/08-acceptance.md)。本文把 M2 细化到可以开工的程度，不改动架构结论；和架构文档冲突时以架构文档为准，并回头修正本文。§11 里标明要改架构文档的，已同步修改。
> 本文的工作包是 W0–W13；文中出现的 **W14 一律指 M1 的桌面端技术验证工作包**（[02-desktop-spike.md](../m1/02-desktop-spike.md)），不是 M2 的工作包。

## 1. 目标与范围

### 1.1 完成标准

architecture.md §8 的完成标准是“新用户只用桌面端就能完成安装、添加 provider、接入 Agent”。细化成下面七条：

1. **只用桌面端走完一遍**：在没装过 birdie 的 macOS、Windows、Linux 上，用安装包装好桌面端之后，不打开终端、不手动改任何文件，依次完成：安装本地 Daemon、从预设添加一个 provider、把一个 Agent 接到本地实例，然后这个 Agent 完成一次带工具调用的任务。
2. **4 个 Agent 的完整生命周期**：首批 4 个 Agent（§7.4）都能接入、换模型、发现漂移、断开。断开的标准（§7.1）：接入之后没有别的东西改过这个文件时，文件逐字节还原到接入前，接入前不存在的文件删除；期间被用户或 Agent 自己改过时，只还原 birdie 写的键，别的改动原样保留，文件不删。接入时签发的 API Key 在断开时吊销。
3. **管理操作不再需要 curl**：M1 管理 API 里面向用户的操作，桌面端都能完成（§6.1 的对照表）。
4. **本地 Daemon 的生命周期**：安装、端口被占用时另选端口、升级（等没有进行中的请求再重启）、卸载（先还原所有 Agent）、dev 构建和正式版并存，在三个平台上都验证过。
5. **实机检查**：Windows、Linux 实机检查通过，包括 M1 的 W14 留下的系统输入法、托盘、真实窗口、Linux 钥匙串、中文字体这几项（[02-desktop-spike.md](../m1/02-desktop-spike.md)）。
6. **Agent 可以用声明扩展**：至少一个内置 Agent 完全由声明表达，不靠专属的生成器（§7.2）；把一份第三方声明放进用户目录，确认后能像内置的一样接入、换模型、断开；路径越界、id 或文件和已有声明冲突的声明被拒绝。
7. **发布**：三个平台的安装包和自动更新都可用。`apiVersion` 仍是 `0.x`，定版推到 M3（§11.1 第 17 条）。

### 1.2 做什么

| 范围 | 内容 |
| --- | --- |
| 桌面端外壳 | MyGo 应用、`desktop/ui` 封装层、侧边栏外壳、主题、中英文文案、单实例、托盘、通知 |
| 实例层 | 实例列表的数据结构（M2 只有本地实例，结构上支持多个）、管理 header 存钥匙串、每个实例一条 SSE、兼容性检查 |
| 本地 Daemon | 用户级服务的安装、启动、停止、升级、卸载；端口冲突；生成管理 header 并存进钥匙串；`runtime.json`；出站代理；日志查看；dev 构建隔离（D33） |
| 页面 | 首次运行向导、Agents、Providers、路由组、路由、用量、API Key、设备、设置（§6） |
| 本地 Agent 管理 | 移植 magpie 的 Agent 抽象（Connect / Pick / Drift / Disconnect、stash、applied）和保格式编辑（`pkg/edit`）；**Agent 声明引擎**（§7.2，D37）；首批 4 个 Agent（尽量写成内置声明） |
| Daemon | 桌面端开发中发现的管理 API 调整；`birdied stop`、机器可读的输出、Windows 上不带控制台窗口运行（§5.8） |
| 打包与发布 | `mygo build` 产出三个平台的安装包，安装包里带同版本的纯净版 `birdied`；自动更新；发版 CI |
| 实机检查 | Windows、Linux 实机检查，补完 W14 的人工项 |

### 1.3 不做什么

| 不做 | 放到 |
| --- | --- |
| 远端实例的添加和管理、实例切换器、代理认证和推理地址覆盖（D12） | M3 |
| Agent 在实例之间切换（architecture.md §3.1 的完整流程）。M2 的 Agent 只能指向本地实例，但数据结构里已经记录目标实例（§4.3） | M3 |
| 插件页的确认和启用、订阅账号的新授权界面、额度展示、各处社区插件提示（architecture.md §2.5） | M3。M2 只在实例信息里只读显示 `build` 和插件列表 |
| 构建向导（D31）、“使用我自己构建的 `birdied`” | M3。M2 遇到自定义构建只是不覆盖它（§5.5） |
| `apiVersion` 定为 `1.0`。M2 发布时仍是 `0.x`，桌面端和本地 Daemon 必须同版本（§5.4） | M3（§11.1 第 17 条） |
| Agent 声明的社区索引（从 HTTPS 索引里挑一份下来）。M2 支持内置声明和用户目录里的声明（§7.2） | M3 |
| `build/Dockerfile`、Docker 镜像、Caddy 部署文档 | M3 |
| magpie 的长尾 Agent 功能：Claude Desktop、多个 Claude 配置目录、提示缓存和压缩设置、Codex 后台压缩、WSL 里的 Agent、Agent CLI 的版本更新、会话分析 | 后置（迁移清单 §6） |
| 退出桌面端时还原 Agent（magpie 的“退出时还原”开关） | 不做：Daemon 是用户级服务，桌面端退出后 Agent 照常可用 |

## 2. 工程约定

| 项 | 约定 |
| --- | --- |
| module | 桌面端和 Daemon 在同一个主 module（`github.com/jorben/birdie`，Go 1.27.3，desktop-ui.md §5） |
| 版本锁定 | MyGo、Onevra 锁定版本，开工时以当时的最新版为起点（W14 用的是 MyGo `v0.11.1`、Onevra `source/v0.2026.19`），之后按固定节奏统一升级，不追最新 |
| cgo | 桌面端同样 `CGO_ENABLED=0`。MyGo 不需要 cgo，W14 已经验证能从任一平台交叉编译出三个平台 |
| 第三方依赖 | 主 module 在 M2 第一次引入第三方依赖：MyGo、Onevra 和它们的依赖；`pkg/edit` 用到的 `gopkg.in/yaml.v3`、`github.com/pelletier/go-toml/v2`、`github.com/tidwall/gjson`、`github.com/tidwall/jsonc`；`filememo` 用到的 `github.com/fsnotify/fsnotify`。每一个都登记在 `internal/deptest` 的 `thirdParty` 里，`THIRD_PARTY_NOTICES` 同步补上；`birdied` 的依赖里仍然一个都不能有（已有的规则） |
| 正式版与 dev 构建 | bundle id 正式版是 `io.github.jorben.birdie`，dev 构建是 `io.github.jorben.birdie.dev`（D33）。**用 MyGo 自带的区分，不另造开关**：`mygo.IsDev()` 对 `go run`、`go build`、`go test`、`mygo dev` 为真，对 `mygo build` 为假；`mygo dev` 的应用自动叫 `<Name> Dev`、标识是 `<identifier>.dev`。桌面端启动时按 `IsDev()` 决定应用名（`go run` 没有配置，用 `App.SetName` 设成和 `mygo dev` 一样）、数据目录（§4.3）、钥匙串的 service（显式指定为 bundle id，不随运行方式变）、服务名和默认端口。所以日常开发碰不到正式版的本地 Daemon 和钥匙串；本机跑 `mygo build` 得到的是正式版身份，只在验证安装包时用。**Agent 的配置文件不在隔离范围内**：`~/.claude/settings.json` 这类文件是全局的，dev 构建接入时改的就是真实配置（§7.3：接入前显示它当前指向哪里；开发时可以用环境变量 `BIRDIE_AGENT_HOME` 把 Agent 的根目录指到沙箱） |
| 应用配置 | `mygo.config.ts` 放在仓库根：那是 MyGo 的项目目录，`resources/` 和 `i18n.dir` 都相对它。`main` 指向 `./cmd/birdie-desktop`，`out` 设成 `dist`（默认的 `build` 和 architecture.md §7 留给 Dockerfile 的 `build/` 冲突）。不用 `mygo.json`：它是静态的，读不了环境变量，而版本号（来自 tag）、签名身份、公证用的钥匙串都要在发版时注入（§8）。`mygo.config.ts` 由 Node.js 22.6 以上或 Bun 执行，只有 `mygo dev`、`mygo build`、`mygo generate` 需要；`go build`、`go test` 不需要。文件导出一个普通对象，不 import `mygo-cli`，仓库里不出现 `package.json` |
| 文案（i18n） | 用 MyGo 自带的 i18n（§11 第 5 条）：`mygo.config.ts` 里写 `i18n: {dir: "internal/desktop/locales", source: "en"}`，这个目录下的 `en.json` 和 `zh-Hans.json` 是 ARB 格式，`mygo generate` 写出带类型的 `catalog_gen.go`（生成的代码一起提交，`go build`、`go test` 不依赖 CLI），页面只调用生成的函数，不写字面文字。CI 跑 `mygo i18n check`（键缺失、参数不符、消息语法错都会失败）。布局用伪语言 `en-XA`（文字变长并加括号）和 `ar-XB`（从右到左）验。MyGo 和 Onevra 自己的文案用 `mygo.<key>`、`onevra.<key>` 覆盖；Onevra 已经自带 `zh-Hans`，W14 发现第 3 条只需要个别键的覆盖，不用自己翻一遍 |
| 日志 | 桌面端用 `log/slog` 写到自己的数据目录并按大小轮转；日志里不出现管理 header、API Key 和 Agent 配置里的密钥 |
| 子系统文档 | 每个子系统一份设计文档放在 `docs/subsystems/`（`desktop-shell.md`、`daemonctl.md`、`agents.md` 等），行为变化在同一个提交里更新 |
| 提交 | 沿用现有格式 `type(scope): emoji Subject` |

开工前先摘录 magpie `LESSONS.md` 里和桌面端相关的条目（Agent 配置的读写和还原、用户级服务、GUI、Windows 路径），写成 `docs/m2/02-lessons.md`。M1 的摘录（[03-lessons.md](../m1/03-lessons.md)）只覆盖了 Daemon，并写明桌面端的条目留到 M2 前再摘。

## 3. 仓库与依赖规则

按 architecture.md §7 补上桌面端的部分：

```
birdie/
├── mygo.config.ts            # MyGo 的应用配置（§2）：main 指向 ./cmd/birdie-desktop，out 是 dist
├── resources/                # 应用资源；发版时各平台的 birdied 放在 <os>-<arch>/bin/ 下（§8）
├── cmd/
│   └── birdie-desktop/       # 桌面端入口
├── internal/
│   ├── x/filememo/           # 随 pkg/edit 移植（迁移清单 §2）
│   └── desktop/
│       ├── app/              # 启动、单实例、托盘、通知、正式版和 dev 构建的区分
│       ├── ui/               # 对 Onevra 的封装（desktop/ui）：页面只能用这一层
│       ├── locales/          # ARB 文案：en.json、zh-Hans.json、catalog_gen.go（生成后提交）
│       ├── pages/            # 各页面和首次运行向导
│       ├── instances/        # 实例列表、钥匙串、连接与 SSE、兼容性
│       ├── daemonctl/        # 本地 Daemon：服务、安装、升级、卸载
│       ├── proc/             # 运行子进程，Windows 上不弹控制台窗口（迁移清单 §4.2 里 proc 的最小部分）
│       ├── localhost/        # 本地 Agent 管理：Agent 抽象、stash、applied、同步
│       └── agentdecl/        # Agent 声明的加载、校验、执行引擎（§7.2）
├── pkg/
│   ├── agentdecl/            # Agent 声明的类型定义（纯数据，写声明的人对照它）
│   └── edit/                 # 保格式编辑（移植自 magpie internal/edit）
└── test/desktop/             # 桌面端的集成测试：启动真实的 birdied，用 ui.Tester 驱动页面
```

`spike/desktop/` 在 W1 的外壳跑通后删除，`spike-desktop.yml` 换成正式的桌面端 CI。

**依赖规则**（`internal/deptest`，在 M1 的规则上新增）：

| 规则 | 理由 |
| --- | --- |
| `internal/desktop` 不 import `internal/daemon`，只经 `pkg/client` 访问 Daemon | architecture.md §7 |
| `internal/desktop` 不 import `pkg/plugin`，只能用 `pkg/plugin/decl` | D27 |
| 只有 `internal/desktop/ui` 可以 import Onevra；页面只用 `desktop/ui` | 组件库 API 不稳定，变化时只改一层（desktop-ui.md §5） |
| `pkg/edit` 只依赖标准库、`internal/x` 和登记过的解析库 | 它是 Agent 接入的基础，保持干净 |
| `birdied` 不含 MyGo、Onevra 和 `pkg/edit` 的解析库 | 已有规则的扩展：纯净版 Daemon 不因桌面端变大 |
| `internal/desktop/locales` 只被 `internal/desktop` 引用 | 文案是桌面端的，Daemon 的日志和错误信息是英文 |

## 4. 桌面端结构

### 4.1 进程、状态与界面刷新

- 桌面端是一个 MyGo 进程。界面在主线程绘制；连接 Daemon、读写 Agent 配置、运行子进程都在后台 goroutine 里做，结果用 `mygo.RunOnMain` 写回状态，再 `Invalidate`（W14 发现第 5 条）。
- 每个页面的数据来自内存里的状态：页面打开时拉一次，之后由 SSE 事件增量更新（`config.changed` 时重新拉对应的资源，`route`、`usage` 直接追加）。收到 `resync` 时重新拉全部数据。
- **窗口总能找回来**：单实例锁之外，第二次启动（`OnSecondInstance`）要把已有的窗口带到前面。有托盘时关闭窗口只是隐藏（§11 第 9 条），但 GNOME 默认不显示托盘图标，`NewTray` 成功不代表用户看得见：Linux 上检测不到托盘宿主（StatusNotifierWatcher）时，关闭窗口就是退出。
- W14 观察到窗口不在前台时，后台的更新要过几秒才显示出来。W1 先专门验证 SSE 推送到界面刷新的延迟，不达标就先查清原因，再往下做页面。（W1 已测：macOS 上从写请求到界面这一帧合计约 12 毫秒，其中界面一侧不到 1 毫秒，窗口不在前台、闲置 40 秒后也一样，没有复现；数据见 [../subsystems/desktop-shell.md](../subsystems/desktop-shell.md)。）

### 4.2 `desktop/ui` 封装层

页面只调用这一层，它负责：

| 职责 | 做法 |
| --- | --- |
| 隔离组件库 | 外壳、表格（虚拟化）、图表、树、表单、对话框、Toast、Select、TagInput、可排序列表各包一层，参数只暴露 birdie 用到的 |
| 规避已知的坑 | `Key()` 统一设在外层容器上（W14 发现第 4 条：对 `TextBox` 这样写会 panic） |
| 文案 | 组件里的文字全部来自生成的文案函数；Onevra 自带 `zh-Hans`，个别键用 `onevra.<key>` 覆盖 |
| 中文字体 | 启动时检查系统能不能找到中文字形，找不到就用 `ui.RegisterFont` 注册内嵌的子集字体兜底；Linux 上中英混排没对齐的问题，在真实桌面上确认后统一指定字体族和行高（W14 发现第 1 条和末节） |
| 主题 | 浅色、深色、跟随系统 |
| 密钥的显示 | 统一的“只显示一次”组件：显示明文、复制按钮、关掉后无法再看；同时提醒“明文不会再出现” |

### 4.3 桌面端自己的数据

**桌面端的数据目录不用 MyGo 的默认值。** `App.Path(PathUserData)` 默认是 `<配置目录>/<应用名>`，应用名是 birdie 时，它在 Linux（`~/.config/birdie`）和 Windows（`%AppData%\birdie`，不分大小写）上正好是 Daemon 的默认数据目录：那个目录只有 Daemon 写（D34），而且卸载时“删除桌面端自己的数据”会把用户选择保留的 Daemon 数据一起删掉。所以桌面端启动时用 `App.SetPath` 把 `PathUserData` 和 `PathLogs`（MyGo 的 `crash.log` 写在那里）指到自己的目录：

| 平台 | 正式版 | dev 构建 |
| --- | --- | --- |
| macOS | `~/Library/Application Support/birdie-desktop` | `…/birdie-desktop-dev` |
| Linux | `$XDG_CONFIG_HOME/birdie-desktop`（未设置时 `~/.config/birdie-desktop`） | `…/birdie-desktop-dev` |
| Windows | 配置和状态在 `%APPDATA%\birdie-desktop`；`bin\` 和 `logs\` 在 `%LOCALAPPDATA%\birdie-desktop`（可执行文件和日志不进漫游配置） | 同左，目录名加 `-dev` |

一条测试断言：三个平台上，桌面端的每个目录都不等于、也不在 Daemon 的数据目录（`birdie`、`birdie-dev`）里面。

桌面端不写 Daemon 的数据目录，只读其中两样：`runtime.json`（§5.4）和日志文件（§5.7）。

| 文件 | 内容 |
| --- | --- |
| `instances.json` | 实例列表：本地生成的 id、名字、类型（`local` / `remote`）、管理地址、header 名；M3 再加代理认证和推理地址覆盖。管理 header 的值不在这里，在钥匙串 |
| `agents/stash.json`（0600） | 每个 Agent 接入前的配置：被改的键的原值，加整份文件的快照（§7.1）。**里面可能有用户自己的密钥**，例如接入前写在 `ANTHROPIC_AUTH_TOKEN` 里的厂商 key |
| `agents/applied.json`（0600） | 每个 Agent 被写入的值，用于检测漂移；密钥字段只存哈希。同时记录目标实例 id、写入时的推理地址、签发的 key 的 id |
| `agents/*.agent.json` | 用户放进来的 Agent 声明，以及它们的确认记录（§7.2） |
| `prefs.json` | 界面偏好：主题、上次打开的页面、托盘行为、是否接收预发布版本。语言由 `mygo.App.SetLocale` 自己记住（W1） |
| `bin/birdied` | 本地 Daemon 实际运行的二进制，和升级前的那一份 `birdied.prev`（§5.1、§5.5） |
| `logs/desktop.log` | 桌面端日志 |

写入一律走 `internal/x/atomicfile`；读失败、解析失败当作“未知”，不当作“没有”（[03-lessons.md](../m1/03-lessons.md) §1）。stash 读不出来时，Agent 页显示错误，不允许断开，免得用错误的内容覆盖用户的配置。

**钥匙串**：service 是 bundle id，条目名是 `<实例 id>/admin-header`。Linux 上没有 libsecret 服务时（W14：CI runner 上返回 `errors.ErrUnsupported`），退回到数据目录里的 0600 文件，界面上标明“系统钥匙串不可用，管理 header 存在文件里”（§11 第 8 条）。macOS 上每次重新编译的 dev 构建读钥匙串都会被系统询问一次，所以 dev 构建在 macOS 上直接用这个文件兜底。

### 4.4 实例层

- 每个实例一个 `pkg/client`，加一条 SSE 连接：带 `Last-Event-ID` 重连，退避重试，`ping` 超时视为断线。
- 实例状态：`online`、`offline`、`unauthorized`（`401`）、`incompatible`。本地实例遇到 `401` 时，桌面端经控制 socket 执行 `birdied admin-header rotate <设备名>`，把新值存进钥匙串（architecture.md §4.3）。
- 兼容性：M2 期间 `apiVersion` 是 `0.x`，不承诺兼容（architecture.md §4.2 的开发期例外），所以要求实例的 `apiVersion` 和桌面端的**完全一致**，不一致就是 `incompatible`，页面只显示升级提示。`1.0` 之后（M3）才改成按主版本和 capability 判断。不认识的字段一直忽略。
- 设备名：本地实例的管理 header 组名默认用主机名，首次运行向导里可以改。

## 5. 本地 Daemon 管理（`daemonctl`）

### 5.1 二进制放在哪

- 安装包把纯净版 `birdied` 放在应用资源目录（MyGo 的 `PathResources`，`mygo build` 会连同应用一起签名）。
- **服务不直接运行资源目录里的那份**：应用会被移动、被自动更新整个替换。桌面端把它复制到自己的数据目录 `bin/birdied`（Windows 上在 `%LOCALAPPDATA%` 下，§4.3），服务指向这个固定路径。升级时先停服务，再原子替换这个文件（§5.5）。
- 不放进 Daemon 的数据目录：那里只有 Daemon 写（D34）。

### 5.2 用户级服务

| 平台 | 方式 | 要点 |
| --- | --- | --- |
| macOS | launchd 用户代理（`~/Library/LaunchAgents/<label>.plist`） | `RunAtLoad`、`KeepAlive`（只在异常退出时重启）；W14 已在本机和 CI 验证 |
| Linux | systemd `--user` unit | `Restart=on-failure`；用户登录后启动，不启用 linger |
| Windows | 任务计划，用 XML 定义（`schtasks /Create /XML`），触发器是**当前用户**登录（XML 里写明 `UserId`） | W14 用 `/SC ONCE` 加 `/Run`，路径带空格时转义困难；正式版改用 XML（W14 发现第 7 条）；失败时重启写在任务设置里。两个 W14 没碰到的问题见下 |

服务名是 bundle id 加 `.daemon`：正式版 `io.github.jorben.birdie.daemon`，dev 构建 `io.github.jorben.birdie.dev.daemon`（D33）。服务参数由桌面端写入：`serve --data-dir <目录> --listen 127.0.0.1:<端口> --admin-listen 127.0.0.1:<端口> --log-file <数据目录>/logs/birdied.log`，加上出站代理的环境变量（§5.7）。服务状态以系统的记录为准，不另存一份（参照 magpie `internal/daemon`）。服务定义文件（plist、unit、任务的 XML）里可能有带用户名和密码的代理地址，写成只有本人可读。

**Windows 上的两个问题**，W4 最先解决，方案定不下来时其余部分都不用做：

- **控制台窗口**：`birdied.exe` 是控制台程序，任务计划在用户的登录会话里运行它时会弹出一个常驻的控制台窗口，任务的“隐藏”选项管不了这个。做法（W4 定稿）：同一个 main 包在 Windows 上编两份，控制台程序 `birdied.exe` 给终端用，`-H windowsgui` 链接的 `birdiedw.exe` 给任务计划和桌面端用；经管道读输出不受影响。原计划的“编成 GUI 程序再 `AttachConsole`”不用：shell 不等 GUI 程序结束（magpie #3737）。要在真实的 Windows 桌面上确认：登录后没有窗口（W12）。
- **非管理员账户**：安装包是免管理员安装的，但 CI 的 Windows runner 是管理员，普通用户能不能创建登录触发的任务，CI 测不出来。W12 在非管理员账户上验证；不行就改用 `HKCU\…\Run`。
- 未签名的可执行文件加登录自启加监听端口，容易被 Defender 的启发式规则拦下，记在风险表里（§12）。

Linux 上没有 `systemd --user` 的环境（非 systemd 发行版、没开 systemd 的 WSL）M2 不支持安装本地 Daemon，界面上说明原因。

### 5.3 安装

1. 检查默认端口：正式版 3525 / 3526，dev 构建 3535 / 3536（D33）。被占用就从默认端口往上找空闲的，写进服务参数。
2. 复制 `birdied` 到 `bin/`，写服务定义，启动。
3. 等控制 socket 就绪，再等管理端口的 `/healthz` 返回 200（它在所有状态加载完之后才答话，M1 已保证）。
4. 生成管理 header，把输出的明文存进钥匙串（D17），明文只经过内存，不写日志。先 `birdied admin-header list`：没有这个设备名的组就 `add`，已经有就 `rotate`。卸载时默认保留 Daemon 的数据目录（§5.6），所以重装后这个组多半已经存在，直接 `add` 会得到“已存在”；`rotate` 不改组 id，这台设备以前签发的 key 仍然归它（architecture.md §4.3）。
5. 用这组 header 请求 `/api/v1/info`，在 `instances.json` 里登记本地实例。

任何一步失败都停下，显示原因和日志末尾；已经装上的服务保留，下次打开时从探测这一步继续（§5.4），不会重复安装。

### 5.4 启动时探测

桌面端每次启动，按顺序判断本地实例的状态：

| 状态 | 怎么判断 | 界面 |
| --- | --- | --- |
| 没装 | 系统里没有这个服务 | 首次运行向导，或设置页的“安装本地 Daemon” |
| 装了没运行 | 有服务，没有 `runtime.json`，或 `/healthz` 不通 | “启动”按钮，附日志末尾；原因是端口被别的程序占了时，可以另选端口重写服务参数（之后走“推理地址变了”一行） |
| 管理 header 失效 | `401` | 自动 `rotate`（§4.4） |
| 需要升级 | `apiVersion` 和桌面端的不一致（M2 期间是 `0.x`，§4.4） | 只能升级（§5.5）；是自定义构建时见“自定义构建”一行 |
| 有新版本 | `apiVersion` 一致，但 `bin/birdied` 和安装包里的那份不是同一个文件（§5.5） | 提示，可以忽略 |
| 推理地址变了 | `/api/v1/info` 的 `inferenceURL` 和 `applied.json` 里记的不一样（换过端口） | 提示把已接入的 Agent 改到新地址（§7.3） |
| 自定义构建 | `/api/v1/info` 的 `build` 是 `custom` | 不用纯净版覆盖；只读显示插件列表。`apiVersion` 不一致时页面不可用，给出重新构建的说明（§5.5）：这是定版推到 M3 的代价，`0.x` 期间桌面端每次改了管理 API，自定义构建的用户都要重建 |
| 正常 | 以上都不是 | — |

管理地址从 `runtime.json` 读：Daemon 每次启动都会写入实际监听的地址。

### 5.5 升级

- **纯净版**：“有没有新版本”比的是文件，不是版本号：`bin/birdied` 和安装包资源里那份的 SHA-256 不同就算。版本号只用来显示（`birdied version --client --json`）；本机构建的 `birdied` 版本是 `dev`，比不出新旧。升级时：轮询 `/api/v1/concurrency`，等 `inFlight` 和 `queued` 都归零，最多等 60 秒；超时后让用户选“立即重启”或“稍后”（D32）。然后执行 `birdied stop`（§5.8）停掉 Daemon，把现有的 `bin/birdied` 留作 `birdied.prev`，原子替换，再启动服务，等 `/healthz`。
- **回滚**：新的起不来（`/healthz` 在时限内不通）时，放回 `birdied.prev` 再启动，并显示新版本的日志末尾。Daemon 的状态文件都带 `version`，新版本改了格式后旧版本可能读不了：这种情况下旧版本也起不来，界面如实报告，不再重试。
- **自定义构建**：不用纯净版覆盖，否则插件会消失（D29）。M2 只显示说明：这是自定义构建，用构建它的方式重新构建；需要时给出 `birdie-build` 的命令，插件列表取自 `/api/v1/info`。构建向导在 M3（D31）。
- 自动更新换掉的是应用本身（连同资源目录里的 `birdied`）；本地 Daemon 要等桌面端下次启动时按上面的规则升级。

### 5.6 停止、重启、卸载

- **停止和重启**：一律用 `birdied stop`，不靠服务管理器杀进程。Windows 上没法给别的进程发 SIGTERM（M1 的 e2e 也因此在 Windows 上跳过了这一步），任务计划结束任务等于直接终止，进行中的流会断。
- **卸载**（参照 magpie `internal/uninstall`）：
  1. 先断开所有指向本地实例的 Agent，还原它们的配置，吊销对应的 key；
  2. 停止并删除服务；
  3. 询问是否删除 Daemon 的数据目录（provider、key、用量都在里面），默认不删；
  4. 删除钥匙串条目、`bin/`、桌面端自己的数据。

  桌面端应用本身怎么删由各平台的方式决定（拖进废纸篓、卸载程序、包管理器）。所以“卸载 birdie”放在设置页里，先做完上面这几步，再提示用户删除应用：直接删应用的话，Agent 会留在一个已经不存在的网关上（magpie 遇到过：Codex 每一轮都 502）。

  同一套步骤也能不开界面执行：`birdie-desktop --uninstall-cleanup`。Windows 的卸载程序在删文件之前调用它（MyGo 的 NSIS 钩子 `customUnInstall`，`windows.installerInclude`），这时保留 Daemon 的数据目录，不询问。macOS 拖进废纸篓和 Linux 的包管理器没有可靠的钩子，文档里写明要先在设置页里卸载；没这样做时，留下的是一个仍在运行的本地 Daemon 和指向它的 Agent，照常可用，重装桌面端后能接着管理。

### 5.7 出站代理与日志

- **出站代理**：用户级服务和从 Finder 启动的桌面端都拿不到 shell 里的 `HTTPS_PROXY` 等变量。设置页里填写代理，桌面端写进服务定义的环境变量（`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`），再重启 Daemon。Daemon 仍然只读环境变量（D13）；按 provider 的代理在 provider 编辑器里填（M1 已支持）。
- **日志**：设置页的“查看日志”直接读 Daemon 数据目录里 `logs/birdied.log` 的末尾（桌面端对那个目录只读，§4.3），带搜索和“在文件夹中显示”。只对本地实例提供。

### 5.8 Daemon 侧要补的

| 项 | 内容 | 理由 |
| --- | --- | --- |
| `birdied stop` | 经控制 socket 请 Daemon 优雅退出，和收到 SIGTERM 时一样：等进行中的请求，最多 `--shutdown-timeout` | Windows 上没有别的办法优雅停机；三个平台用同一条路径（§11 第 6 条，architecture.md §2.3 已同步） |
| Windows 上不带控制台窗口 | `birdied.exe` 编成 GUI 子系统，启动时附着到父进程的控制台（§5.2） | 任务计划运行控制台程序会弹出常驻的窗口 |
| 机器可读的输出 | `birdied version --client --json`、`birdied admin-header list/add/rotate --json` | 桌面端解析输出，不靠匹配人看的文字 |
| `GET /keys` 加 `lastUsedAt` | 每个 API Key 最近一次通过认证的时间，只在内存里记，重启后为空 | Agents 页用它确认接入生效了（§7.3） |
| `apiVersion` 仍是 `0.x` | M2 不定版（§11.1 第 17 条）。`/plugins`、`/accounts` 和授权流程要到 M3 才有界面来用，`pkg/plugin` 还有 8 条待改的接口问题（[07-codex-prototype.md](../m1/07-codex-prototype.md) §3），现在冻结等于没验证就承诺只增不改。M2 里每次改动管理 API 的形状都把 `0.x` 的次版本加一，桌面端据此要求同版本（§4.4） | architecture.md §4.2 已同步 |
| 桌面端发现的问题 | 开发页面时发现的管理 API 缺口，趁 `0.x` 合入 | M1 计划 §13 的风险“M1 定下的管理 API 不符合桌面端的需要” |

## 6. 页面

### 6.1 页面清单与管理 API 对照

页面划分参照 magpie 的 GUI（迁移清单 §4.2），代码一行不迁。

| 页面 | 内容 | 用到的管理 API |
| --- | --- | --- |
| 首次运行向导 | §6.2 | 下面各页的子集 |
| Agents | 本机发现的 Agent、版本、接入状态、目标实例（M2 固定为本地）、主模型和次要字段、漂移状态；接入、换模型、修复漂移、断开（§7）；每个已接入的 Agent 显示它的 key 最近一次请求的时间（接入有没有生效，以这个为准，§7.3）；每一行标出声明的来源（内置 / 用户目录），非内置的要确认，内容变了要重新确认（§7.2） | `/models`、`/keys`（新增 `lastUsedAt`，§5.8）、`/info` |
| Providers | 列表；从预设新建（区域、套餐）；编辑（key 只显示末尾 4 位，不带 `secret` 的保留原值）；按 provider 的代理；测试连接；刷新模型；删除时如果被路由组引用，列出这些组 | `/presets`、`/providers*`、`/providers/{id}/test`、`/providers/{id}/models/refresh` |
| 模型 | 当前实例的全部模型，带目录元数据（上下文窗口、价格、推理档位）；目录的来源和更新 | `/models`、`/catalog`、`/catalog/refresh` |
| 路由组 | 树形展示嵌套；成员拖拽排序；策略（order / rotate / smart）；`auto/*` 只读 | `/groups*` |
| 路由 | 实时的路由 trace 列表和详情（候选、冷却、谁回答的、耗时）；冷却中的 key 及清除；进行中的请求数 | `/routes`、SSE `route`、`/rests`、`/concurrency` |
| 用量 | 按天、模型、provider、key 的汇总图表，时区用本机的；明细表（虚拟化，游标分页）；未计价的记录单独标出 | `/usage/summary`、`/usage/records`、SSE `usage` |
| API Key | 列表（`<设备>/<名字>`、限定的模型、签发设备已移除的标记）；手动签发（给不由桌面端管理的客户端用，明文只显示一次）；吊销 | `/keys*` |
| 设备 | 各组管理 header；为新设备生成一组（明文只显示一次）；轮换；移除时列出这台设备签发的 key，默认勾选“一起吊销”（architecture.md §4.3）；不能移除当前设备自己的那一组 | `/admin-headers*` |
| 设置 | 实例设置（`firstByteTimeout`、用量保留月数）；本地 Daemon（状态、端口、出站代理、日志、重启、升级、卸载）；桌面端（主题、语言、托盘、开机启动桌面端、接收预发布版本）；关于（版本、`build`、插件列表只读） | `/settings`、`/info`、`/plugins`（只读） |

M3 再加：实例列表、插件页（确认、启用）、订阅账号。

### 6.2 首次运行向导

1. **欢迎**：说明 birdie 会在本机装一个后台服务，以及它监听的地址只在本机。
2. **安装本地 Daemon**（§5.3）：显示进度；设备名默认是主机名，可以改。
3. **添加 provider**：选预设，填 key（和区域、套餐），测试连接，拉到模型列表即算完成。可以跳过。
4. **接入 Agent**：列出本机发现的 Agent；选一个和一个模型，接入（§7.3）。提示是否需要重启那个 Agent。可以跳过。
5. **完成**：显示推理地址，以及怎么确认 Agent 已经在走 birdie（路由页能看到它的请求）。

向导中途退出后，下次打开从没做完的那一步继续；每一步做完的结果都已经落在 Daemon 或 Agent 配置里，不存“向导进度”。

### 6.3 交互约定

- 所有修改带 `revision`；`409 revision_conflict` 时提示“已被另一台设备修改”，重新读取后让用户再改一次（M1 计划 §8.1）。
- 删除和吊销都要二次确认，列出影响（被哪些组引用、哪个 Agent 正用着这个 key）。
- Daemon 离线时页面保留最后的数据，顶部显示离线横幅，修改按钮不可用。
- 错误按 `code` 显示用户能做的下一步，`message` 作为详情（[03-lessons.md](../m1/03-lessons.md) §3：修原因，不只改措辞）。一条测试遍历 `pkg/api` 里的错误码常量，每个都要在两种语言的文案里有对应的条目。

## 7. 本地 Agent 管理（`localhost`）

### 7.1 核心机制（移植 magpie）

移植 magpie `internal/agent` 的核心（`agent.go`、`agents.go`、`applied.go`、`stash.go`，约 4,400 行）和 `internal/edit`（约 4,100 行，迁移清单 §4.1），机制保持不变：

| 机制 | 内容 |
| --- | --- |
| Agent / Field | 每个 Agent 声明：检测方式（可执行文件、配置目录）、配置文件位置、字段（每个字段有 `Get`、`Set`、可选值）。次要字段默认跟随主模型 |
| stash | 接入前把要改的键的原值存进 `stash.json`，断开时按它还原，不靠猜。同时存一份整个文件的快照（接入前的字节，文件不存在也记下来） |
| 断开时怎么还原 | 文件此刻的内容还等于 birdie 最后一次写完的样子（没有别的东西动过）：直接放回快照，接入前不存在的文件删除，结果逐字节等于接入前。不相等（用户或 Agent 自己改过）：只把 birdie 写的键按 stash 改回去，其余改动保留，文件不删。这就是 §1.1 第 2 条的定义 |
| stash 里的密钥 | 被覆盖的键里可能有用户自己的密钥（接入前的 `ANTHROPIC_AUTH_TOKEN`、`apiKey`）。它们必须存下来才能还原，所以 `stash.json` 是 0600，内容不进日志、不进界面、不离开本机。D20 说的“不读 Agent 的登录信息和凭证文件”指的是不拿它们去用、不交给 Daemon；为了还原而原样保存被覆盖的配置键不在此列，这里写明 |
| applied | 记录写进去的值（密钥只记哈希）。之后配置被别的东西改了，就是漂移：`unwired`（birdie 的配置被删了）、`replaced`（地址、key 或模型被换了）、`unreachable`（目标实例连不上，或 key 被吊销）、`moved`（配置没变，但实例的推理地址变了，§7.3）。magpie 另有 `bypassed`（配置是对的，但 Agent 的环境变量盖过了它）和 `proxied`，靠读 Agent 的会话文件判断，不迁；改用“这个 key 最近一次请求的时间”让用户自己看出来（§7.3） |
| 只改自己的键 | 保格式编辑：保留注释、顺序、缩进、BOM、换行符；只动 birdie 写的键 |
| Notice | Agent 只在启动时读配置的，接入或换模型后提示重启它 |

去掉的部分见迁移清单 §4.2：`Join`、Remote picks、WSL 孪生、大量长尾字段。magpie 的插件 Agent（`agentplug`，JS 插件里的 `connect` 代码）不迁，换成下面的声明（§7.2）。

### 7.2 用声明扩展支持的 Agent

**支持的 Agent 要能扩展，但不能靠在桌面端里加代码。** 桌面端是 MyGo 原生 UI，编译后不能动态加载界面或逻辑代码，而且要签名、公证、打包；一旦某个 Agent 需要桌面端里有专门的代码，用户就得连桌面端一起自己构建，这正是 D27 要避免的事。Daemon 侧的插件（D21、D22）也不行：Daemon 不碰任何 Agent（D2），而且那样一来加一个 Agent 就要重新构建 `birdied`。

**做法：一个 Agent 就是一份声明，桌面端有一个通用引擎照着做**（D37）。声明说明「在哪些文件、用哪种格式、把哪些键写成什么」，引擎负责检测、保格式编辑、stash、applied、漂移、还原、同步（§7.1、§7.3 的机制一律复用）。

```json
{
  "schema": "birdie.agent/v0",
  "id": "example-cli",
  "name": "Example CLI",
  "protocol": "chat",
  "detect": { "bin": ["example"], "dir": ["~/.example"] },
  "connect": "config",
  "files": [
    {
      "path": "~/.example/config.json",
      "format": "json",
      "dirEnv": ["EXAMPLE_HOME"],
      "fields": [
        { "key": "api.baseUrl", "kind": "endpoint", "value": "{{endpoint}}" },
        { "key": "api.key",     "kind": "secret",   "value": "{{apiKey}}" },
        { "key": "api.model",   "kind": "model",    "value": "{{model}}" },
        { "key": "api.models",  "kind": "modelList", "shape": "map",
          "each": { "name": "{{model.name}}", "limit": { "context": "{{model.context}}" } } }
      ]
    }
  ],
  "notice": "restart"
}
```

| 声明里的东西 | 说明 |
| --- | --- |
| `protocol` | `chat` / `responses` / `anthropic` / `gemini`。它决定 `{{endpoint}}` 的值：推理地址加上这种协议的客户端惯用的后缀（`chat`、`responses` 是 `/v1`，另两种不带）；要自己拼的用 `{{origin}}`（不带后缀的推理地址） |
| `detect` | 可执行文件名和配置目录，用来判断本机装没装。引擎只在 `PATH` 里找这个文件，查版本时用引擎固定的参数运行，声明不能给参数 |
| `connect` | 接入方式。`config`：改 Agent 的配置文件。`launch`：给只从环境变量读地址和 key 的 Agent 用，birdie 不改它的配置，而是在它的目录里写自己的文件（一个 0600 的 env 文件，可选一个设置文件），接入的结果是一条启动命令。后一类 Agent 很多，所以它是一等的接入方式，不是某个 Agent 专属的生成器 |
| `files` | 要动的文件，可以多个（Codex 要写配置和模型目录两个文件）。每个文件有路径（可以按平台给不同的值）、格式（`json` / `jsonc` / `toml` / `yaml` / `env`）、可以覆盖目录的环境变量名、`owned`（这个文件是 birdie 新建并独占的，断开时删除） |
| `fields` | 要写的键（支持 `a.b.c` 这样的路径和 TOML 的表）、`kind`（`endpoint` / `secret` / `model` / `modelList` / `fixed`）、值的模板（`{{endpoint}}`、`{{origin}}`、`{{apiKey}}`、`{{model}}`、`{{instanceName}}`），以及可选的 `follows`（跟随主模型的次要字段） |
| `modelList` | 模型列表用 `each` 给出每个模型一项的模板（`{{model.id}}`、`{{model.name}}`、`{{model.context}}`、`{{model.maxOutput}}`、`{{model.efforts}}`），`shape` 是数组还是以模型 id 为键的对象。各家的列表形状都不一样，用具名的样式会变成每个 Agent 一个枚举 |
| `generator` | 模板表达不了的值才用具名生成器（目前预计只有 Codex 的模型目录）。生成器实现在桌面端的 Go 代码里，声明不能自带代码；需要新生成器的 Agent 要等一个 birdie 版本，这是这套方案明确的边界 |
| `notice` | `restart` 表示改完要重启那个 Agent |

**声明从哪里来**：

| 来源 | 说明 |
| --- | --- |
| 内置 | 编在桌面端里（首批 4 个 Agent，§7.4），随版本更新，不需要确认 |
| 用户目录 | `<桌面端数据目录>/agents/*.agent.json`，放进去并在界面上确认后生效 |
| 社区索引 | M3：从 HTTPS 索引里挑一份下来，确认方式和用户目录一样 |

**非内置的声明按“等同代码”对待**（§11.1 第 15 条）。声明本身是数据，但它指挥桌面端往用户的配置文件里写任意的固定值，而很多配置文件里的值会被当作命令执行：Claude Code 的 `hooks`、Codex 的 `notify`、OpenCode 里 MCP 服务的 `command`，`env` 格式的文件如果是 shell 的启动文件也一样。所以它的风险和社区插件（D25）是同一级的，下面这些限制只是缩小范围，不能让一份不可信的声明变得安全：

- **确认时看到的是它实际要写的内容**：非内置的声明第一次出现要所有者确认。确认框先给出风险说明（措辞比照社区插件），再给出一次试写（dry-run）的完整差异：每个文件的路径、每个键写入的值，`fixed` 的值原样显示，密钥打码。声明的内容哈希变了要重新确认；它是数据，重新确认确实能挡住变化，这一点和插件按模块确认（D26）不同。确认之前，这份声明不出现在 Agent 列表里，引擎不为它读写任何文件。
- **id 和 key 名**：非内置声明的 id 不能和内置的或已经加载的相同，重复的拒绝加载。它签发的 API Key 名字是 `ext-<id>`，和内置 Agent 的名字分开：清理旧 key 是按名字做的（§7.3 第 5 步），重名会吊销别的 Agent 的 key。
- **文件冲突**：两份声明（包括内置的）要写同一个文件的同一个键时，后加载的那份拒绝加载。
- **路径**：只能以 `~/`、`${XDG_CONFIG_HOME}`、`${APPDATA}` 或 `dirEnv` 里列出的环境变量开头，不能含 `..`；解析符号链接之后必须仍在用户主目录或标准配置目录下，并且不在禁区里：birdie 自己的两个数据目录、shell 的启动文件、`~/.ssh`、各平台的自启动目录（`LaunchAgents`、`systemd/user`、`autostart`）。禁区只是兜底，列不全。**加载时检查一次，每次读写之前再检查一次**：环境变量和符号链接都会变。内置声明例外的只有一条：目录来自 Agent 自己的变量（`CLAUDE_CONFIG_DIR`、`CODEX_HOME`）时可以在主目录之外，那是这些 Agent 的合法用法。
- **只碰声明里的键**：引擎只读写 `fields` 列出的键，文件内容不出本机，也不写进日志。`kind: secret` 的键不显示在界面上，漂移检测只比较哈希。
- **看不懂就不加载**：`schema` 版本比桌面端认识的新，或者有不认识的字段、`kind`、`connect`、生成器时，拒绝加载并提示“需要更新桌面端”，不做部分执行。

**内置的 Agent 也用这套声明**：拿真实的 Agent 把声明的数据模型验一遍，才敢让别人照着写，和 M1 用一个真实的 Codex 插件原型校验 `pkg/plugin` 是同一个做法。预计 Claude Code 是纯 `config` 声明，OpenCode 靠 `modelList` 的模板，agy 是 `launch`，Codex 的模型目录要一个生成器。哪个 Agent 确实表达不出来，就保留为 Go 代码，并把缺口记进文档，不硬凑；完成标准（§1.1 第 6 条）只要求至少一个内置 Agent 完全由声明表达。

声明的类型定义放在 `pkg/agentdecl`（纯数据，和 `pkg/plugin` 无关：那是 Daemon 的插件接口）。写声明的人用 `go run ./cmd/birdie-desktop --check-agent <文件>` 校验：打印解析出来的路径，并输出和确认框里一样的试写差异。

### 7.3 接入一个 Agent 的步骤

M2 只有本地实例，是 architecture.md §3.1 完整流程的子集：

1. **确认推理地址**：取 `/api/v1/info` 的 `inferenceURL`（本地实例监听具体地址，一定有值），请求它的 `/healthz`，返回的 `instanceId` 必须和管理面一致（D36）。
2. **选模型**：从本地实例的 `/api/v1/models` 实时取，不缓存（D10）。
3. **说明会改什么**：这个 Agent 的配置现在已经指向别处时（另一个网关如 magpie、厂商的地址、另一份 birdie），接入前显示“当前指向 X，断开时会还原到它”。dev 构建额外提示它改的是真实的 Agent 配置（§2）。
4. **签发 key**：`POST /keys`，名字是 Agent 的 id（非内置声明是 `ext-<id>`，§7.2），dev 构建加 `-dev`（D33）。
5. **写配置**：存 stash 和文件快照，写地址、key、模型，记 applied（含目标实例 id、推理地址和 key 的 id）。
6. **清理旧 key**：`DELETE /keys?name=<名字>&keep=<新 key 的 id>`，清掉同名的旧 key 和重装留下的孤儿 key。

第 4、5 步失败时，Agent 配置保持不变，已签发的新 key 立即吊销。**换模型**只改模型字段，不换 key。**断开**：按 §7.1 的规则还原，再吊销 key；Daemon 离线导致吊销失败时，提示用户之后到 API Key 页删除那个 key 的名字。

**接入之后保持同步**（参照 magpie 的 `Rewire` 和 `SyncCatalog`；只在桌面端运行时做，启动时补一次）：

- **推理地址变了**（本地 Daemon 换了端口）：已接入的 Agent 处于 `moved`，桌面端提示并一次把它们的地址改到新的，key 和模型不动。设置页里改端口时走同一条路径，改之前列出受影响的 Agent。
- **模型列表变了**（provider、路由组有增减，SSE `config.changed`）：重新生成写在 Agent 配置里的模型列表（OpenCode 的 `models`、Codex 的模型目录），applied 跟着更新，不算漂移。
- **主模型没了**（provider 被删、模型下线）：Agents 页标出“模型已不在实例上”，让用户重新选，不自动换。

**接入有没有生效**：配置写对了不等于 Agent 真的在用它，shell 里导出的 `ANTHROPIC_BASE_URL` 之类的变量会盖过配置文件，而从 Finder 启动的桌面端看不到用户 shell 的环境。所以 Agents 页显示每个 Agent 的 key 最近一次请求的时间（`GET /keys` 的 `lastUsedAt`，§5.8），接入后一直是“还没有请求”时给出可能的原因。

### 7.4 首批 4 个 Agent

四个尽量都写成内置声明（§7.2），表达不出来的部分保留为 Go 代码。第 4 个是 Antigravity CLI（`agy`）：Google 已经用它取代了 Gemini CLI，M1 的真实 Agent 验收也改用了 agy（[08-acceptance.md](../m1/08-acceptance.md) §1），architecture.md §2.2 和迁移清单 §4.2 已同步（§11 第 1 条）。

| Agent | 配置位置 | 写什么 | 协议 | 参照 magpie |
| --- | --- | --- | --- | --- |
| Claude Code | `~/.claude/settings.json`（设了 `CLAUDE_CONFIG_DIR` 时用它）的 `env` | `ANTHROPIC_BASE_URL`（推理地址，不带 `/v1`）、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL`；档位字段 `ANTHROPIC_DEFAULT_OPUS_MODEL`、`_SONNET_`、`_HAIKU_`、`_FABLE_`、`ANTHROPIC_SMALL_FAST_MODEL`、`CLAUDE_CODE_SUBAGENT_MODEL` 默认跟随主模型（不写的话 Claude Code 后台用的 haiku 等模型名在网关上找不到） | Anthropic Messages | `claude.go`；`/etc/claude-code/managed-settings.json` 优先级更高时提示 |
| Codex CLI | `~/.codex/config.toml`（设了 `CODEX_HOME` 时用它） | `model_provider = "birdie"`；`[model_providers.birdie]`：`base_url = <推理地址>/v1`、`wire_api = "responses"`、key 写在 `experimental_bearer_token`（不用 `env_key`：桌面端没法替用户设环境变量）；`model`；模型目录 `model_catalog_json`（上下文窗口、推理档位，取自 `/api/v1/models`） | Responses | `codex.go`、`codexcat` |
| OpenCode | `~/.config/opencode/opencode.json` 或 `.jsonc`（`XDG_CONFIG_HOME`、`OPENCODE_CONFIG_DIR`） | `provider.birdie`：`npm: "@ai-sdk/openai-compatible"`、`options.baseURL = <推理地址>/v1`、`options.apiKey`、`models`（带推理档位）；`model = "birdie/<模型>"` | Chat Completions | `agents.go` 里的 OpenCode 部分 |
| Antigravity CLI（agy） | 只从环境变量读地址和 key（`GOOGLE_GEMINI_BASE_URL`、`GEMINI_API_KEY`），不读 `.env` | 不改用户自己的 `~/.gemini/antigravity-cli/settings.json`：在它旁边写 birdie 自己的 `birdie-settings.json`（`modelProvider: "gemini"`、`model`、`customModelsConfig.customModels`）；key 和地址写进同目录的 0600 文件 `birdie.env`。接入的结果是一条启动命令：`agy --settings <birdie-settings.json> --model <模型>`，环境变量从 `birdie.env` 读；可选在 shell 配置里加一个 `agy` 函数（§11 第 2 条）。这就是 §7.2 的 `launch` 接入方式，两个文件都是 `owned` | Gemini | `agy.go`。magpie 的教训：把 `modelProvider` 写进用户的 `settings.json`，所有 agy 都改用 API key，远程控制等依赖 Google 登录的功能全没了 |

**Codex 断开时的 provider 表**：默认整表删除，做到逐字节还原。magpie 的做法是表一旦写入就保留，因为 Codex 的会话记着 provider 名，表删了之后恢复这些旧会话会报找不到 provider。W8 开工时对照当时的 Codex 版本核实这一点；确实需要保留时，改成保留表、去掉其中的 key，并在 §1.1 第 2 条里注明这是唯一的例外。

每个 Agent 都要有的测试：真实格式的配置 fixture（带注释、BOM、CRLF、空文件、文件不存在、读不出来、配置目录是链接）；接入、换模型、断开之后逐字节比较；漂移的三种状态；用临时 HOME 和各 Agent 的配置目录变量，绝不碰真实目录（迁移清单 §4.1 的 `agentenv`）。

### 7.5 安全边界

- 桌面端不读任何 Agent 的登录信息或凭证文件（D20），只读写声明里列出的配置键。被覆盖的键的原值（其中可能有用户自己的密钥）只存在 0600 的 `stash.json` 里，用途只有还原（§7.1）。
- 写进 Agent 配置的 key 是 birdie 自己签发、只对本地实例有效的，可以随时吊销。
- 日志里只记 Agent id、文件路径和改了哪些键，不记值。

## 8. 打包、发布与自动更新

用 MyGo 的 `mygo build`，配置是仓库根的 `mygo.config.ts`（§2）。版本号、macOS 的签名身份、公证用的钥匙串都由它从环境变量读：`BIRDIE_VERSION`（发版 workflow 从 tag 算出）、`MACOS_SIGNING_IDENTITY`、`NOTARY_KEYCHAIN`，读不到时分别是 `0.0.0-dev`、ad hoc 签名、不公证。

| 平台 | 产物 | 说明 |
| --- | --- | --- |
| macOS | `.app` 和 `.dmg`，`darwin/arm64` 和 `darwin/amd64` | Developer ID 签名并公证（§11 第 3 条）；本机构建是 ad hoc 签名 |
| Windows | NSIS 安装包（装在 `%LOCALAPPDATA%\Programs`，不需要管理员权限），amd64 和 arm64 | 不做代码签名（§11 第 3 条），SmartScreen 会拦，文档写明首次打开的方法。NSIS 在 Linux runner 上装（`apt-get install nsis`），不用 Windows runner |
| Linux | `.tar.gz` 加 `install.sh`（装在用户目录，能自动更新）、`.deb`、`.rpm`，amd64 和 arm64 | 依赖 GTK 3、libsecret；推荐依赖 `fonts-noto-cjk` 和 AppIndicator（托盘）。包管理器装的不自动更新，由包管理器升级 |

- **安装包里带 `birdied`**：`mygo build` 之前，发版 workflow 先为每个目标平台交叉编译纯净版 `birdied`（`CGO_ENABLED=0`，用 `-ldflags -X …/buildinfo.Version=<tag>` 写入和桌面端相同的版本），放到 `resources/<os>-<arch>/bin/`；MyGo 只把目标平台的那一份装进包里，并和应用一起签名。`resources/` 下的这些二进制不进仓库。
- **自动更新**：`mygo keygen` 生成更新签名密钥，公钥写进 `mygo.config.ts` 的 `updates`，私钥只放在 CI secret `MYGO_UPDATER_PRIVATE_KEY` 里；发布到 GitHub Releases。这和系统的代码签名证书无关，Windows 不签名也照常能更新。私钥丢了的话，已经装上的应用就收不到更新，所以要另外离线备份。构建时读不到私钥就直接让 CI 失败：MyGo 在没有私钥时只警告、照样出包，那种包装上之后再也收不到更新。
- **发版 CI**：照 `../litemd/.github/workflows/build.yml` 的结构做，secrets 用同一组名字（§11 第 3 条）。推 `v*` tag 时：先建一个草稿 prerelease，三个平台并行构建（macOS 在 macOS runner 上签名公证，Windows 和 Linux 在 Linux runner 上），`mygo build -upload` 把安装包和更新清单传到草稿，全部成功后发布为 prerelease。prerelease 不会成为 `latest`，已装的应用默认不会更新到它；设置页里打开“接收预发布版本”（`mygo.Updater.SetPrereleases(true)`）的才会，发版前就用这个开关验证自动更新。验证没问题后手动 `gh release edit <tag> --prerelease=false --latest` 转正。各平台的纯净版 `birdied` 一起上传（D29 的官方产物表）。M1 的 `release check` 继续在同一次推送上跑。
- **macOS 签名的做法**（照 litemd）：workflow 把 `APPLE_CERTIFICATE`（base64 的 `.p12`）导进一个临时钥匙串，签名身份从导进去的证书里按 `APPLE_TEAM_ID` 读出来，`notarytool store-credentials` 存好公证凭据，再把 `MACOS_SIGNING_IDENTITY` 和 `NOTARY_KEYCHAIN` 写进环境让 `mygo.config.ts` 读；跑完删掉临时钥匙串。本机构建读不到这两个变量，就是 ad hoc 签名。
- **版本**：M2 发布 tag `v0.2.0`，桌面端和 Daemon 同一个版本号（§11 第 7 条）；`apiVersion` 仍是 `0.x`。Daemon 和桌面端要不要分开发版留到 M3 前决定（architecture.md §9）。
- **Windows 卸载**：`windows.installerInclude` 指向一个 NSIS 脚本，在 `customUnInstall` 里调用 `--uninstall-cleanup`（§5.6）。
- **体积**：W14 的原型去掉符号表后是 12.9 MB，其中 Onevra 的图标表约 1.2 MB 源码。打包时看一下要不要裁剪。

## 9. 测试策略

| 层次 | 做法 |
| --- | --- |
| `pkg/edit` | 移植 magpie 的测试，加上 BOM、CRLF、注释、空文件的 fixture；三个平台都跑 |
| `localhost` | §7.4 末尾那些；每个 Agent 的 fixture 用真实版本的配置文件 |
| `agentdecl` | 内置声明全部过一遍校验（表驱动）；必须被拒绝的声明每种各一个用例：路径含 `..`、绝对路径、环境变量指到主目录外、符号链接逃逸、落在禁区里、id 和内置的重复、和另一份声明写同一个键、`schema` 太新、有不认识的字段；加载之后把目录换成指向外面的符号链接，写入时被拒绝；一份只有声明、没有 Go 代码的第三方 Agent 走完接入、换模型、漂移、断开，它签发的 key 名带 `ext-` 前缀；确认框里的试写差异和实际写入的一致 |
| 还原 | 两种情况各有用例（§7.1）：期间没人动过，断开后逐字节等于接入前（包括文件原本不存在）；期间加了别的键、改了格式，断开后只少了 birdie 的键，别的改动都在 |
| 目录 | 三个平台上桌面端的目录都不落在 Daemon 的数据目录里（§4.3） |
| `daemonctl` | 在三个平台的 CI 上真的安装一个测试用的用户级服务（独立的服务名、端口、数据目录），启动、`stop`、升级替换、新版本起不来时回滚、保留数据目录后重装（管理 header 走 `rotate`）、卸载，确认不留残余（W14 已经这样做过）。CI 的 Windows runner 是管理员账户，非管理员账户和“没有控制台窗口”留给 W12 |
| 页面 | `ui.Tester` 无窗口渲染和操作（W14 发现第 6 条）：单元测试用假的数据源；`test/desktop` 的集成测试启动从当前代码编出的真实 `birdied`，用 `ui.Tester` 走完首次运行向导和各页面的主要操作。三个平台都在 CI 上跑；截图作为 CI 产物，人看，不做像素比较 |
| 真实窗口 | macOS 上用 `mygo-automation` 跑一遍冒烟（打开、切页面、读元素树）；Windows、Linux 在 W12 实机检查 |
| 真实 Agent | 沿用 M1 的容器做法（`test/manual/agents/`）：加一个只在开发时用的小工具，调用 `localhost` 包把 Agent 接到容器里的 `birdied`，再让 4 个 Agent 各跑一遍“运行、修 bug、再运行”的任务，最后断开并比较配置。这样 Linux 上的配置写入能自动验证；macOS、Windows 在 W12 用真实的 Agent 手动验证 |

测试一律用临时 HOME 和临时的 Agent 配置目录；碰真实用户目录的测试算 bug（[03-lessons.md](../m1/03-lessons.md) §4）。

## 10. 工作分解

“规模”是相对大小（S < M < L < XL），不是工期估计。

| # | 工作包 | 依赖 | 规模 | 主要产出 | 验收 |
| --- | --- | --- | --- | --- | --- |
| W0 | 准备 | — | S | `docs/m2/02-lessons.md`（magpie LESSONS 的桌面端条目）；§3 的目录骨架；新增的依赖规则；第三方依赖登记；桌面端 CI（三个平台编译、`ui.Tester` 测试，Linux runner 装 GTK、CJK 字体） | 空骨架上 CI 全绿；故意让页面直接 import Onevra，依赖测试报出来；`birdied` 的依赖里没有新增的第三方模块 |
| W1 | 外壳与 `desktop/ui` | W0 | M | §4.1、§4.2：应用外壳、侧边栏、主题、文案、字体兜底、单实例和第二次启动找回窗口、托盘（含检测不到托盘宿主时的行为）、`mygo.config.ts`、正式版和 dev 构建的区分；删除 `spike/desktop/` | 中英文切换、浅色深色、1x 和 2x 截图；后台更新到界面刷新的延迟有测量结果；dev 构建和正式版的单实例锁、数据目录互不影响；数据目录不落在 Daemon 的数据目录里（§4.3 的测试）；窗口隐藏后再启动一次能把它带回来 |
| W2 | `pkg/edit` 与 `filememo` | W0 | M | 移植和测试（§9） | 三个平台上测试全过；BOM、CRLF、注释在编辑后保持不变 |
| W3 | 实例层 | W0 | M | §4.3、§4.4：`instances.json`、钥匙串（含 Linux 的文件兜底）、连接、SSE 重连和 resync、兼容性、`401` 处理 | 集成测试：真实 `birdied` 重启后 SSE 自动恢复并补发或 resync；`apiVersion` 主版本不同时状态为 `incompatible`；钥匙串的值被删后自动 `rotate` 并恢复 |
| W4 | 本地 Daemon 管理 | W3 | L | **先做 Daemon 侧**（§5.8）：`birdied stop`、`--json` 输出、`GET /keys` 的 `lastUsedAt`、Windows 上不带控制台窗口；再做 §5：`proc`、服务（三个平台）、安装、探测、升级和回滚、停止、卸载（含 `--uninstall-cleanup`）、出站代理、日志 | 三个平台 CI 上：安装、端口被占用时另选、`stop` 时进行中的流正常结束（含 Windows）、升级时等空闲再替换、新版本起不来时回滚、保留数据目录后重装成功、卸载后不留残余；dev 和正式版两套服务同时运行互不影响；自定义构建不被覆盖；`apiVersion` 不一致时要求升级。Windows 上没有窗口这一项在本机或虚拟机的真实桌面上先确认一次，不等 W12 |
| W5 | 页面一 | W1、W3 | L | Providers、模型、API Key、设备、设置（§6.1） | `test/desktop` 里走通每个页面的主要操作；`409` 冲突、离线、`401` 都有对应的界面；密钥只显示一次 |
| W6 | 页面二 | W1、W3 | L | 路由组、路由、用量（§6.1） | 嵌套组的树和拖拽排序；路由页实时出现新的 trace；用量按本机时区汇总，和 `/usage/summary` 的结果一致；明细滚动加载 |
| W7 | Agent 管理核心与声明引擎 | W2、W3 | XL | §7.1、§7.2、§7.3：Agent 抽象、stash 和快照、applied、漂移、key 的签发和清理、推理地址核对、地址和模型列表的同步；`pkg/agentdecl` 的类型、加载与校验、路径限制（加载时和写入前）、`config` 和 `launch` 两种接入方式、`modelList` 模板、确认流程和试写差异、`--check-agent` | 用一份测试专用的假 Agent 声明走完接入、换模型、漂移、断开；§9 里“还原”“`agentdecl`”两行的用例全部通过；写配置失败时新 key 被吊销；`stash.json` 读不出来时拒绝断开；本地 Daemon 换端口后已接入的 Agent 被改到新地址 |
| W8 | 4 个 Agent | W7 | XL | §7.4 的四个 Agent，尽量写成内置声明，模板不够用的补生成器 | 每个 Agent 的 fixture 测试；容器里 4 个 Agent 接入后都完成任务，断开后配置按 §7.1 还原（§9）；至少一个 Agent 完全由声明表达；用声明表达不出来的保留为 Go 代码，缺口记进 `docs/subsystems/agents.md` |
| W9 | Agents 页与首次运行向导 | Agents 页：W5、W7；向导：还要 W4、W8 | M | 先做 §6.1 的 Agents 页（含声明的来源、确认和重新确认、最近一次请求的时间、同步提示），W8 的 Agent 做完一个接上一个；再做 §6.2 的向导 | `test/desktop`：从“没装”开始走完向导，接入一个假 Agent；中途退出后从没做完的那一步继续；用户目录里新放的声明在确认前不出现在列表里，确认框里有风险说明和试写差异 |
| W10 | 卸载与桌面集成收尾 | W4、W8 | S | §5.6 的卸载、托盘菜单（本地 Daemon 状态、打开窗口、退出）、通知（本地 Daemon 意外停止、有新版本） | 卸载后 Agent 配置全部还原、key 被吊销、服务和钥匙串条目被删 |
| W11 | 打包与发布 | W1、W4 | L | §8：`mygo.config.ts` 的发版部分、各平台的 `birdied` 进 `resources/`、三个平台的安装包、自动更新和“接收预发布版本”开关、NSIS 卸载钩子、发版 CI | 推预发布 tag `v0.2.0-rc.1`：三个平台的安装包都能装上并启动，macOS 的通过公证；再推 `rc.2`：打开“接收预发布版本”的 `rc.1` 自动更新到它，没打开的不动；安装包里的 `birdied` 版本和 tag 一致 |
| W12 | 实机检查与真实 Agent 验收 | 全部 | M | W14 留下的 4 项人工检查：三个平台的系统输入法（拼音候选框的位置和上屏）、Windows 和 Linux 的托盘、Windows 和 Linux 的真实窗口（Windows 11 的 Mica 和自绘标题栏、150% 缩放；Linux 的标题栏、2x、中英混排对齐）、装有 GNOME Keyring 或 KWallet 的 Linux 桌面上的钥匙串；Windows 的**非管理员账户**上安装、登录后本地 Daemon 自动启动且没有控制台窗口、Defender 没有拦截；GNOME 上没有托盘时关闭窗口的行为；三个平台用真实的 Agent 走完 §1.1 第 1、2 条 | 每一项都有明确结论，写进 `docs/m2/` 的验收笔记。需要用户的 Windows、Linux 机器 |
| W13 | 收尾 | 全部 | M | 子系统设计文档；`THIRD_PARTY_NOTICES`；M2 验收笔记；把桌面端还没用到的管理 API（`/plugins`、`/accounts`）和 M2 里改过的地方列成清单，交给 M3 定 `1.0`；正式发布 | §1.1 七条完成标准全部通过 |

依赖关系：

```
外壳        W0 → W1
编辑        W0 → W2 ─┐
实例        W0 → W3 ─┴→ W7 → W8 ─┬→ W9（Agents 页只要 W5、W7；向导还要 W4、W8）
本地 Daemon      W3 → W4 ────────┴→ W10（还要 W4）
页面        W1 + W3 → W5、W6
发布        W1 + W4 → W11
收尾        W0–W11 全部 → W12 → W13
```

- W2、W3、W4 不依赖界面，可以和 W1 同时开始；W4 的 Daemon 侧改动（`birdied stop`、`--json`）最先做。
- W8 里四个 Agent 互相独立，可以逐个完成；顺序是 Claude Code（纯 `config` 声明，先把引擎走通）、Codex、OpenCode、agy。
- W11 不等页面做完：外壳和 `daemonctl` 能跑之后就搭打包和发版流程，越早发现签名、安装包的问题越好。
- W0 已于 2026-12-07 完成。magpie LESSONS 的桌面端条目摘在 [02-lessons.md](02-lessons.md)，末尾列了要落实到各工作包的待办。实现时的取舍：
  - **骨架**：§3 的包先各有一个 `doc.go` 写明职责和对应的章节；`desktop/ui` 只有骨架用到的几个封装（主题、标题、正文、主窗口），`pages` 只有一个显示应用名的首页，`cmd/birdie-desktop` 打开一个窗口显示它。`mygo.config.ts`、`resources/` 随应用配置放到 W1，`internal/x/filememo` 随 `pkg/edit` 放到 W2：现在建只会是没人验证过的空壳。
  - **依赖**：主 module 引入 MyGo `v0.11.1`、Onevra `source/v0.2026.19`（开工时的最新版，和 W14 相同），连同它们链接进来的 purego、go-text/typesetting、`golang.org/x/{image,net,text}` 登记在 `internal/deptest` 的 `thirdParty`，`THIRD_PARTY_NOTICES` 附上许可证原文。`pkg/edit` 的解析库到 W2 引入时再登记。仓库加入 `go.work.sum`。
  - **新的依赖规则**：桌面端的规则从 `internal/desktop` 扩大到 `cmd/birdie-desktop` 和 `test/desktop`；`cmd/birdied` 和 `pkg/birdied` 不能依赖任何第三方模块（取代原来只禁 MyGo、Onevra 的那条，`pkg/birdied` 是自定义构建的入口，所以也在内）；只有 `desktop/ui` 能直接 import Onevra（看直接的 import，页面经 `desktop/ui` 间接用到不算）；`pkg/edit` 只依赖标准库、`internal/x` 和登记过的解析库；`pkg/agentdecl` 只依赖标准库；`internal/desktop/locales` 只被桌面端引用。每条都有构造依赖图的用例；在真实代码上故意让页面直接 import Onevra、让 `pkg/birdied` 链接 MyGo、让 `internal/daemon/api` 引用文案，三处都被报出来。
  - **CI**：没有单独的桌面端 job。`test` 的三个平台本来就跑 `go test -race ./...`，桌面端的测试在里面；Linux 上先装 GTK 3 和 `fonts-noto-cjk`，页面测试的截图作为产物 `desktop-shots-<os>` 上传。`cross-build` 的 6 个目标加上 `cmd/birdie-desktop`，并用 `go version -m` 检查编出来的 `birdied` 除了 `pkg/plugin` 没有别的依赖。开了模块缓存。`spike-desktop.yml` 按计划在 W1 删掉原型时一起删。
  - **两处顺带的修正**：引入第三方依赖后，`go.work` 下要加载完整的模块图，而 `test/fakeplugin` require 的主 module `v0.0.0` 并不存在（以前就加载不了，只是没触发过），所以 fakeplugin 的 `go.mod` 只对 `v0.0.0` replace 到本地。`birdie-build` 原来 `go list -m -json all`，现在要下载桌面端那些模块的元数据，离线测试会失败；改成只列主 module 和插件（[../subsystems/build.md](../subsystems/build.md)）。
- W1 已于 2026-12-07 完成，设计和测试写在 [../subsystems/desktop-shell.md](../subsystems/desktop-shell.md)。验收各项：中英文切换、浅色深色、1x 和 2x 截图（`internal/desktop/pages`，CI 产物）；后台更新到界面刷新的延迟有测量结果（macOS 真实窗口，合计约 12 毫秒，界面一侧不到 1 毫秒，§4.1）；dev 构建和正式版的单实例锁（子进程跑真实的锁）、数据目录（`internal/x/appdirs` 的测试，以及 macOS 上两种身份同时运行）互不影响；数据目录不落在 Daemon 的数据目录里（同一条测试，三个平台）；窗口隐藏后再启动一次能把它带回来（macOS 真实窗口，`mygo-automation`）。实现时的取舍：
  - **`mygo` CLI 用 go.mod 的 `tool` 指令**锁在和库相同的 v0.11.1（`go tool mygo …`），照 litemd 的做法，不要求另装。它带进 go.mod 的模块只是工具的依赖，不链接进任何二进制，不登记在 `thirdParty`。
  - **`resources/` 和应用图标放到 W11**：目录里要放的是各平台的 `birdied` 和图标，W1 没有东西可放。托盘先用一个画出来的模板图标。
  - **目录规则合到 `internal/x/appdirs`**：Daemon 的 `config.DefaultDataDir` 和桌面端的目录都由它算，“桌面端的目录不落进 Daemon 的数据目录”这条测试才能两边一起看；行为和原来的 `DefaultDataDir` 一致。
  - **语言不存 `prefs.json`**：`mygo.App.SetLocale` 自己记住选择（§4.3 的表已改）。
  - **兜底字体**是 Noto Sans SC 的子集：GB 2312 一级汉字加文案里的字，约 800 KB，只在 Linux 上 `fc-list :lang=zh` 没有结果时注册。只放文案里的字会小得多，但用户自己输入的中文（provider 名、路由组名）就成了空白。CI 的 Linux job 在安装 `fonts-noto-cjk` 之前跑一条测试，确认这时中文确实画得出来；故意不注册时这条测试报“画出 0 个像素”。
  - **Linux 上托盘宿主的检测**调用 `gdbus` 或 `dbus-send`，问不出结果就按没有托盘处理（关闭即退出）：MyGo 的检测不公开，为此引入 D-Bus 库不值得。
  - **设置页先做桌面端自己的部分**（主题、语言、版本），其余页面是占位，等 W5、W6、W9。
  - **`spike/desktop/` 和 `spike-desktop.yml` 已删**，代码留在提交 `652c774`。CI 的 Linux job 加了 `mygo i18n check`、`mygo generate` 后检查 `catalog_gen.go` 没有变化、`mygo vet`（用 Node.js 24 读 `mygo.config.ts`）。
  - **从右到左**：`ui.Tester` 的 `SetDirection` 没有镜像这个布局，`ar-XB` 只在真实窗口里看过（是镜像的）；`en-XA` 在测试里检查每一页的文字都经过文案函数。
- W2 已于 2026-12-07 完成，见 [../subsystems/edit.md](../subsystems/edit.md)：`pkg/edit` 和 `internal/x/filememo` 连同 magpie 的 620 个测试原样移植，三个平台的 CI 都跑；`appdir.Gone` 换成调用方设置的钩子 `edit.MissingDir`（W7 由 `localhost` 设置）；YAML 用上游的 `gopkg.in/yaml.v3`；解析库的版本和 magpie 快照相同，登记在 `thirdParty`。
- W4 的 Daemon 侧（§5.8）已于 2026-12-07 完成，见 [../subsystems/daemon-server.md](../subsystems/daemon-server.md)、[auth.md](../subsystems/auth.md)：`birdied stop`（控制 socket 的 `POST /control/v1/stop`，和 SIGTERM 同一条退出路径，默认等到退出完成；e2e 在三个平台上确认进行中的流完整结束）；`version`、`admin-header` 等的 `--json`；`GET /keys` 的 `lastUsedAt`（只在内存里）；`apiVersion` 改为 `0.2`。**Windows 的控制台窗口改了做法**：不编成 GUI 程序加 `AttachConsole`，而是同一个 main 包编两份，控制台程序 `birdied.exe` 给终端用，`-H windowsgui` 的 `birdiedw.exe` 给任务计划用。magpie 走过 `AttachConsole` 这条路：shell 不等 GUI 程序结束，提示符先回来，输出和输入都乱了（magpie #3737），最后另加了一个 `.com` 启动器。e2e 检查两份的 PE 子系统，Windows 上确认经管道读 `birdiedw` 的输出正常；登录后没有窗口仍要在真实的 Windows 桌面上看（W12）。
- W3 已于 2026-12-07 完成，见 [../subsystems/instances.md](../subsystems/instances.md)。验收的三项都在真实的 `birdied` 上测：重启后 SSE 自动恢复并 resync（同一个 Daemon 重连时补发错过的事件）；`apiVersion` 不一致时 `incompatible`（M2 期间要求完全一致，验收里写的“主版本不同”是 `1.0` 之后的规则）；钥匙串的值被删、或者值已经失效时自动 rotate 并恢复。另外做了 `internal/desktop/proc`（Windows 上子进程不弹窗口，W4 也要用）和调用 `birdied` 子命令的 `daemonctl.Birdied`。
- W4 的 `daemonctl` 已于 2026-12-07 完成，见 [../subsystems/daemonctl.md](../subsystems/daemonctl.md)。验收各项由真的安装用户级服务的测试覆盖，在 CI 的三个平台上跑：安装、端口被占用时另选、`stop` 时进行中的流正常结束（三个平台，含 Windows）、升级时等空闲再替换、新版本起不来时回滚、保留数据目录后重装（`rotate`）、卸载后不留残余、两套服务同时运行互不影响。“自定义构建不被覆盖”和“`apiVersion` 不一致时要求升级”是界面上的判断（`Probe` 和实例层给出 `build`、`apiVersion`），在设置页（W5）做。取舍：服务定义带版本标记，旧的由调用方用 `Rewrite` 重写；Windows 的出站代理写进 `--env-file`（任务计划不能带环境变量），`birdied serve` 只从里面认代理变量。Windows 上没有窗口、非管理员账户仍待 W12。
- W7 已于 2026-12-07 完成，见 [../subsystems/agents.md](../subsystems/agents.md)。验收各项在真实的 `birdied` 上测：一份测试专用的假 Agent 声明（只有声明，没有 Go 代码）走完接入、换模型、漂移、断开；§9 里“还原”“`agentdecl`”两行的用例全部通过；写配置失败时新 key 被吊销；`stash.json` 读不出来时拒绝断开；本地 Daemon 换端口后已接入的 Agent 被改到新地址。取舍：stash 和 applied 分开两个文件，applied 记每个文件最后一次写完时的哈希，断开时据此决定逐字节放回快照还是只还原 birdie 的键；接入时记下键路径上第一个不存在的一级，断开时把 birdie 新建、此时为空的上级一起去掉；`{{file:N}}` 也能用在字段的值里（Codex 的 `model_catalog_json` 要指向 birdie 写的模型目录文件）；确认记录在 `agents/confirmed.json`。确认框的界面在 W9，生成器在 W8。
- W8 已于 2026-12-07 完成，见 [../subsystems/agents.md](../subsystems/agents.md) 的“首批 4 个 Agent”。四个**都完全由声明表达**（Codex 的模型目录用生成器 `codex-model-catalog`）；每个 Agent 的 fixture 测试；容器里 4 个真实的 Agent 用桌面端同一套代码接入后都完成了任务，断开后配置逐字节还原（agy 自己会重新排版它的 `settings.json`，内容不变）。Codex 0.174.0 上核实了断开后删掉 provider 表不影响恢复旧会话，维持整表删除。声明表达不了的三处（OpenCode 的按档位 `variants`、agy 的按档位模型、Claude Code 的 managed-settings 提示）记在 agents.md，不影响接入和对话。为 agy 给 `modelList` 加了 `mapKey`。
- W5、W6 已于 2026-12-07 完成，见 [../subsystems/pages.md](../subsystems/pages.md)。`test/desktop` 在真实的 `birdied` 上走通每个页面的主要操作；`409`（设置页、Providers 编辑、路由组）、离线、`401` 和需要升级都有对应的界面；密钥只显示一次；路由组的树、拖拽排序；路由页实时出现新的 trace；用量按本机时区汇总并和 `/usage/summary` 一致、明细游标分页。为了在 Windows 上也能按本机时区汇总，Daemon 的 `tz` 加认 `±HH:MM` 偏移，`apiVersion` 因此是 `0.3`。设置页里本地 Daemon 一节的操作经 `pages.LocalDaemon` 由 app 实现（W9 接上）。
- W9、W10 已于 2026-12-07 完成，见 [../subsystems/pages.md](../subsystems/pages.md)、[desktop-shell.md](../subsystems/desktop-shell.md)。`test/desktop` 从“没装”开始走完向导并接入一个假 Agent，中途退出后从没做完的那一步继续，用户目录里新放的声明确认前不出现、确认框里有风险说明和试写差异；`app` 的 `controller` 把实例层、`daemonctl`、Agent 管理接到页面上。W10：设置页和 `--uninstall-cleanup` 的卸载都是“先还原 Agent 并吊销 key，再删服务、`bin/`、钥匙串条目和桌面端的数据”，测试确认 Agent 配置还原、key 被吊销、桌面端数据删掉、Daemon 数据保留；托盘菜单显示本地 Daemon 的状态；本地 Daemon 意外停止、有新版本时发通知。向导只记“走完了”一条，其余从 Daemon 和 Agent 配置推出来。
- W11 已于 2026-12-07 完成（macOS 公证除外），见 [../subsystems/release.md](../subsystems/release.md)。`mygo.config.ts` 的发版部分、`scripts/bundle-birdied.sh` 把纯净版 `birdied` 编进 `resources/<os>-<arch>/bin`、`scripts/check-package.sh` 检查包里有它且版本对（MyGo 缺了平台目录只提示）、NSIS 卸载钩子、更新插件（原生界面的窗口）、`release.yml`、每次推送的打包检查和 Windows 安装包装卸检查。推了 `v0.2.0-rc.1`、`rc.2`：三个平台的安装包装上并启动（macOS 本机、Linux 容器、Windows CI runner）；打开“接收预发布版本”的 `rc.1` 在三个平台上都自动更新到 `rc.2`，没打开的不动；包里的 `birdied` 版本和 tag 一致。**阻塞**：仓库里没有 Apple secret，macOS 包是 ad hoc 签名、没有公证（预发布版照发并附安装方法，正式版会失败）。CI 的 Windows 装卸检查发现卸载后留下 `%LOCALAPPDATA%\birdie-desktop`，已修。
- W13 已于 2026-12-07 完成到能做的程度：验收笔记 [03-acceptance.md](03-acceptance.md)（七条完成标准的状态和依据、W12 的待做清单、交给 M3 的管理 API 清单、无人值守期间的决定）。W12 需要用户的 Windows、Linux 实机，正式版 `v0.2.0` 等 W12 和 Apple secret。

**自用节点**：W0–W5、W7、W8 里的 Claude Code 和 Codex，再加 W9 的 Agents 页。到这里就能用桌面端装好本地 Daemon、添加 provider、把自己的 Agent 接上去日常使用，之后的工作在真实使用中验证。自己用的是带 Codex 插件的自定义构建时，插件的确认和账号授权在 M2 里还没有界面，仍然用 `birdied plugins confirm` 和 curl。

## 11. 评审确认的事项（2026-12-06）

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 1 | 首批第 4 个 Agent | 用 Antigravity CLI（agy）替换 Gemini CLI；architecture.md §2.2 和迁移清单 §4.2 同步修改 | Google 已经用 agy 取代 Gemini CLI；M1 的真实 Agent 验收用的就是 agy，链路已经实测走通 |
| 2 | agy 的接入形态 | birdie 自己的 `birdie-settings.json` 加 0600 的 `birdie.env`，接入结果是一条启动命令；在 shell 配置里加 `agy` 函数默认不做，用户勾选才写 | agy 只从环境变量读地址和 key，没法只靠改配置文件接入；改 shell 配置比较侵入，而且要覆盖 zsh、bash、fish、PowerShell |
| 3 | 代码签名 | **照 litemd 的发布 workflow 做，secrets 用同一组名字**（§8）：`MYGO_UPDATER_PRIVATE_KEY`、`APPLE_CERTIFICATE`、`APPLE_CERTIFICATE_PASSWORD`、`APPLE_ID`、`APPLE_TEAM_ID`、`APPLE_APP_SPECIFIC_PASSWORD`。macOS 用 Developer ID 签名并公证；Windows 安装包不做代码签名 | 同一个所有者的证书和流程，已经在 litemd 上跑通；签名身份不单独配置，导入证书后从钥匙串里读出 |
| 4 | Linux 的发布格式 | `.tar.gz` 加 `install.sh`、`.deb`、`.rpm` 三种都发（MyGo 默认） | tar.gz 能自动更新；deb、rpm 方便声明 GTK、libsecret、字体等依赖 |
| 5 | 界面语言与 i18n 方案 | 先上简体中文和英文两套，**用 MyGo 自带的 i18n**（见 §2 的「文案」一行）：`internal/desktop/locales/` 下每种语言一个 ARB 文件，`mygo generate` 生成带类型的函数，`mygo i18n check` 校验，加一种语言只是加一个文件 | 不自己造方案：它带 ICU 复数和日期数字格式、伪语言（`en-XA`、`ar-XB`）验布局、库文案的命名空间覆盖，而且 Onevra 自己就是这套 |
| 6 | 新增运维子命令 `birdied stop` | 加；architecture.md §2.3 的子命令表同步修改 | Windows 上没有别的办法优雅停止 Daemon；升级和卸载都要用 |
| 7 | M2 的版本号 | 发布 tag `v0.2.0`，桌面端和 Daemon 同版本。`apiVersion` 原定这时定为 `1.0`，第二轮评审改为推到 M3（§11.1 第 17 条） | M1 用的是 `v0.1.0-rc.1` |
| 8 | 钥匙串不可用时 | 退回到应用数据目录里的 0600 文件，界面上标明 | 只发生在没有 libsecret 服务的 Linux 上；本地实例的数据目录本来就对同一用户可读，文件兜底没有降低门槛。不兜底的话这些机器上桌面端不能用 |
| 9 | 关闭窗口时 | 有托盘时关闭窗口只是隐藏，托盘菜单里“退出”才退出桌面端；退出桌面端不影响本地 Daemon | Daemon 是服务，桌面端只是界面；托盘显示本地 Daemon 的状态 |
| 10 | 桌面端开机启动 | 默认关闭，设置页可以打开 | 本地 Daemon 作为服务已经开机启动，Agent 不依赖桌面端 |
| 11 | **支持的 Agent 要能扩展** | 一个 Agent 就是一份声明，桌面端有通用引擎照着做；内置的 Agent 也用这套声明（§7.2）。architecture.md 加决策 D37 和 §3.3。安全边界在第二轮评审里加强（§11.1 第 15 条） | 桌面端不能动态加载代码，也不该让用户为了加一个 Agent 自己构建桌面端（D27 的同一个理由）；Daemon 侧插件不行，因为 Daemon 不碰 Agent（D2） |

### 11.1 第二轮评审（2026-12-07）

对照代码和 MyGo v0.11.1 的文档复查了一遍，下面这些是查出来并已经改进正文的。

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 12 | 桌面端的数据目录 | 不用 MyGo 的默认值，用 `App.SetPath` 指到 `birdie-desktop`（dev 构建加 `-dev`）；Windows 上可执行文件和日志放 `%LOCALAPPDATA%`（§4.3） | 默认是 `<配置目录>/<应用名>`，在 Windows 和 Linux 上和 Daemon 的默认数据目录是同一个：违反 D34，卸载时还会删掉用户要保留的 Daemon 数据 |
| 13 | 应用配置和 dev 构建的区分 | 用 `mygo.config.ts`，放在仓库根；dev 和正式版用 `mygo.IsDev()` 区分，不另造 `-ldflags` 开关（§2） | `mygo.json` 是静态的，读不了发版时要注入的版本号、签名身份和公证钥匙串；MyGo 的 dev 构建本来就叫 `<Name> Dev`、标识是 `<identifier>.dev`，正好是 D33 |
| 14 | “逐字节还原”的定义 | 期间没人动过文件就放回快照，逐字节一致；被改过就只还原 birdie 写的键。stash 是 0600，里面可能有用户自己的密钥，只用来还原（§7.1） | 原来的说法在文件被用户或 Agent 改过时是错的，删文件会丢数据；stash 存密钥这件事原来没有交代 |
| 15 | 非内置的 Agent 声明 | **按“等同代码”对待**：确认框给风险说明和试写的完整差异；id、key 名、文件都不能和已有的冲突；路径在每次读写前重新检查，并有禁区；看不懂的声明整份拒绝（§7.2）。architecture.md 的 D37 和 §3.3 同步 | 能往配置文件里写任意的值就等于能执行命令（Claude Code 的 `hooks`、Codex 的 `notify`、MCP 的 `command`）；按名字清理 key 时 id 重复会吊销别的 Agent 的 key |
| 16 | 声明的数据模型 | 多个文件；`config` 和 `launch` 两种接入方式；模型列表用每项的模板；`{{endpoint}}` 的后缀由协议决定。完成标准改为至少一个内置 Agent 完全由声明表达（§1.1、§7.2） | 原来的示例只有一个文件，表达不了 Codex 和 agy；只读环境变量的 Agent 是一大类；原来的完成标准和“表达不出来就保留为 Go”矛盾 |
| 17 | **`apiVersion` 的定版** | **推到 M3**。M2 发布时仍是 `0.x`，桌面端和本地 Daemon 必须同版本，不一致就要求升级（§4.4、§5.4）。architecture.md §4.2 和 §8 同步 | `/plugins`、`/accounts` 和授权流程要到 M3 才有界面来用，`pkg/plugin` 还有 8 条待改的接口问题，在 M2 冻结等于没验证就承诺只增不改。代价：`0.x` 期间管理 API 一变，自定义构建的用户就要重建 |
| 18 | Windows 上的本地 Daemon | `birdied.exe` 编成 GUI 子系统并附着父进程的控制台；任务的触发器写明当前用户；非管理员账户和 Defender 在 W12 实机验证（§5.2） | 任务计划运行控制台程序会弹出常驻的窗口；CI 的 runner 是管理员，测不出普通用户的情况 |
| 19 | 接入之后的同步 | 推理地址变了改写已接入的 Agent；模型列表变了重新生成；Agents 页显示每个 key 最近一次请求的时间，`GET /keys` 加 `lastUsedAt`（§7.3、§5.8） | 原计划只有“标出来、不自动换”，端口一变所有 Agent 都连不上；配置写对了不等于 Agent 真的在用 |
| 20 | 安装、升级、卸载的补漏 | 管理 header 先查再 `add` 或 `rotate`；升级比文件哈希，新版本起不来时回滚；`--uninstall-cleanup` 和 Windows 的卸载钩子（§5.3、§5.5、§5.6） | 卸载默认保留 Daemon 数据，重装时 `add` 会报“已存在”；本机构建的版本是 `dev`，比不出新旧 |
| 21 | 窗口和更新 | 第二次启动把窗口带回来，检测不到托盘时关闭即退出（§4.1）；加“接收预发布版本”开关（§8） | GNOME 默认没有托盘，窗口隐藏后没有入口；原来的 W11 验收要从预发布版自动更新，而预发布版默认不会被更新到 |

## 12. 风险

| 风险 | 对策 |
| --- | --- |
| MyGo、Onevra 迭代快，API 变化 | 锁定版本，按固定节奏升级；页面只用 `desktop/ui`，变化只改一层；MIT 许可，必要时 fork |
| 真实窗口的表现和 `ui.Tester` 不一样（Windows 的 Mica 和自绘标题栏、Linux 的托盘和中英混排） | W1 起每个阶段都在 macOS 真实窗口上冒烟；W12 的实机检查不能省，需要用户提供 Windows、Linux 机器 |
| Agent 的配置格式随版本变化（M1 刚遇到 Codex 0.174 改了请求形状） | 每个 Agent 的 fixture 用真实版本的文件，并记录版本；容器里的真实 Agent 验收可以随时重跑；漂移检测能发现配置被 Agent 自己改写 |
| 范围失控：magpie 的 Agent 代码 6.9 万行，长尾功能很多 | 只做 4 个 Agent 的端点、key、模型和必要的次要字段；长尾功能列在 §1.3，不在 M2 里加 |
| Agent 声明的数据模型不够用 | 内置的 Agent 尽量用声明写，先用真实 Agent 把数据模型验一遍；表达不出来的保留为 Go 代码并记下缺口；声明带 `schema` 版本号，看不懂的整份拒绝 |
| 一份恶意的 Agent 声明借配置文件执行命令 | 非内置声明按“等同代码”对待（§7.2）：确认框给风险说明和完整的试写差异，内容变了重新确认；路径限制和禁区只是缩小范围。M3 做社区索引时再决定要不要签名或审核 |
| 写坏用户的 Agent 配置 | stash 加逐字节还原的测试；读失败当作未知；只改自己的键；所有测试用临时目录 |
| Windows 安装包和 `birdied.exe` 没有代码签名 | SmartScreen 会拦安装包，文档写明首次打开的方法；未签名的程序加登录自启加监听端口可能被 Defender 拦，W12 实机验证，拦得厉害时再考虑买证书（§11 第 3 条） |
| `apiVersion` 停在 `0.x`：桌面端一更新，本地 Daemon 就必须跟着升级，自定义构建的用户要重建 | 纯净版由桌面端自动升级，带回滚（§5.5）；M2 里管理 API 的改动尽量攒在一起；M3 定 `1.0` 后恢复“只有低于最低版本才要求升级” |
| 更新签名的私钥丢失 | 私钥放 CI secret，另外离线备份；丢了只能让用户手动重装 |
| Linux 发行版差异（GTK、libsecret、托盘扩展、CJK 字体） | 包里声明依赖；钥匙串兜底（§11 第 8 条）；字体兜底（§4.2）；GNOME 托盘需要 AppIndicator 扩展，写进文档 |
| Windows 上的服务和进程管理（任务计划、控制台窗口、非管理员账户、优雅停止、路径里的空格） | 任务计划用 XML 定义；`birdied.exe` 不带控制台窗口（§5.2），W4 一开始就在真实桌面上确认；停止一律走 `birdied stop`；CI 在 Windows 上真的装服务，非管理员账户在 W12 验证 |
| 后台更新界面不及时（W14 观察到过） | W1 先测量并查清原因，再做依赖实时推送的路由页 |
