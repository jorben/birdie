# M2 实施计划：桌面端 + 本地 Daemon

> 状态：草案（2026-12-06），待评审。§11 列出需要确认的事项，确认后再开工。
> 依据：[../architecture.md](../architecture.md)（决策编号 D1–D37 同该文 §0）、[../desktop-ui.md](../desktop-ui.md)、[../magpie/10-migration-notes.md](../magpie/10-migration-notes.md) §4（桌面端的迁移清单）、M1 的结论：[桌面端技术验证](../m1/02-desktop-spike.md)、[验收笔记](../m1/08-acceptance.md)。本文把 M2 细化到可以开工的程度，不改动架构结论；和架构文档冲突时以架构文档为准，并回头修正本文。§11 里标明要改架构文档的，确认后同步修改。
> 本文的工作包是 W0–W13；文中出现的 **W14 一律指 M1 的桌面端技术验证工作包**（[02-desktop-spike.md](../m1/02-desktop-spike.md)），不是 M2 的工作包。

## 1. 目标与范围

### 1.1 完成标准

architecture.md §8 的完成标准是“新用户只用桌面端就能完成安装、添加 provider、接入 Agent”。细化成下面七条：

1. **只用桌面端走完一遍**：在没装过 birdie 的 macOS、Windows、Linux 上，用安装包装好桌面端之后，不打开终端、不手动改任何文件，依次完成：安装本地 Daemon、从预设添加一个 provider、把一个 Agent 接到本地实例，然后这个 Agent 完成一次带工具调用的任务。
2. **4 个 Agent 的完整生命周期**：首批 4 个 Agent（§7.4）都能接入、换模型、发现漂移、断开。断开后，Agent 的配置文件逐字节还原到接入前；接入前不存在的文件删除。接入时签发的 API Key 在断开时吊销。
3. **管理操作不再需要 curl**：M1 管理 API 里面向用户的操作，桌面端都能完成（§6.1 的对照表）。
4. **本地 Daemon 的生命周期**：安装、端口被占用时另选端口、升级（等没有进行中的请求再重启）、卸载（先还原所有 Agent）、dev 构建和正式版并存，在三个平台上都验证过。
5. **实机检查**：Windows、Linux 实机检查通过，包括 M1 的 W14 留下的系统输入法、托盘、真实窗口、Linux 钥匙串、中文字体这几项（[02-desktop-spike.md](../m1/02-desktop-spike.md)）。
6. **Agent 可以用声明扩展**：首批 4 个 Agent 本身就是内置声明（§7.2）；把一份第三方声明放进用户目录，确认后能像内置的一样接入、换模型、断开；路径越界的声明在加载时被拒绝。
7. **发布**：三个平台的安装包和自动更新都可用，`apiVersion` 定为 `1.0`（architecture.md §4.2）。

### 1.2 做什么

| 范围 | 内容 |
| --- | --- |
| 桌面端外壳 | MyGo 应用、`desktop/ui` 封装层、侧边栏外壳、主题、中英文文案、单实例、托盘、通知 |
| 实例层 | 实例列表的数据结构（M2 只有本地实例，结构上支持多个）、管理 header 存钥匙串、每个实例一条 SSE、兼容性检查 |
| 本地 Daemon | 用户级服务的安装、启动、停止、升级、卸载；端口冲突；生成管理 header 并存进钥匙串；`runtime.json`；出站代理；日志查看；dev 构建隔离（D33） |
| 页面 | 首次运行向导、Agents、Providers、路由组、路由、用量、API Key、设备、设置（§6） |
| 本地 Agent 管理 | 移植 magpie 的 Agent 抽象（Connect / Pick / Drift / Disconnect、stash、applied）和保格式编辑（`pkg/edit`）；**Agent 声明引擎**（§7.2，D37）；首批 4 个 Agent（都是内置声明） |
| Daemon | 桌面端开发中发现的管理 API 调整；`birdied stop`（§5.8）；`apiVersion` 定为 `1.0` |
| 打包与发布 | `mygo build` 产出三个平台的安装包，安装包里带同版本的纯净版 `birdied`；自动更新；发版 CI |
| 实机检查 | Windows、Linux 实机检查，补完 W14 的人工项 |

### 1.3 不做什么

| 不做 | 放到 |
| --- | --- |
| 远端实例的添加和管理、实例切换器、代理认证和推理地址覆盖（D12） | M3 |
| Agent 在实例之间切换（architecture.md §3.1 的完整流程）。M2 的 Agent 只能指向本地实例，但数据结构里已经记录目标实例（§4.3） | M3 |
| 插件页的确认和启用、订阅账号的新授权界面、额度展示、各处社区插件提示（architecture.md §2.5） | M3。M2 只在实例信息里只读显示 `build` 和插件列表 |
| 构建向导（D31）、“使用我自己构建的 `birdied`” | M3。M2 遇到自定义构建只是不覆盖它（§5.5） |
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
| 正式版与 dev 构建 | bundle id（MyGo 配置里的 `identifier`）正式版是 `io.github.jorben.birdie`，dev 构建是 `io.github.jorben.birdie.dev`（D33）。**默认编出来的是 dev 构建**，只有发版 CI 编正式版：桌面端自己读一个由 `-ldflags -X` 注入的变量（默认值是 dev），据此决定 bundle id、应用名、数据目录、钥匙串条目名、服务名和默认端口，这样本地 `go run` 和 `mygo dev` 永远碰不到正式版的本地 Daemon、钥匙串和 Agent 配置。注意 MyGo 的 `App.Path(PathUserData)` 是按**应用名**而不是 bundle id 取目录（`~/.config/<Name>`、`%AppData%\<Name>`），所以 dev 构建的应用名也要不同 |
| 文案（i18n） | 用 MyGo 自带的 i18n（§11 第 5 条）：`mygo.json` 里写 `i18n: {dir: "locales", source: "en"}`，`locales/en.json` 和 `locales/zh-Hans.json` 是 ARB 格式，`mygo generate` 写出带类型的 `catalog_gen.go`（生成的代码一起提交，`go build`、`go test` 不依赖 CLI），页面只调用生成的函数，不写字面文字。CI 跑 `mygo i18n check`（键缺失、参数不符、消息语法错都会失败）。布局用伪语言 `en-XA`（文字变长并加括号）和 `ar-XB`（从右到左）验。MyGo 和 Onevra 自己的文案用 `mygo.<key>`、`onevra.<key>` 覆盖；Onevra 已经自带 `zh-Hans`，W14 发现第 3 条只需要个别键的覆盖，不用自己翻一遍 |
| 日志 | 桌面端用 `log/slog` 写到自己的数据目录并按大小轮转；日志里不出现管理 header、API Key 和 Agent 配置里的密钥 |
| 子系统文档 | 每个子系统一份设计文档放在 `docs/subsystems/`（`desktop-shell.md`、`daemonctl.md`、`agents.md` 等），行为变化在同一个提交里更新 |
| 提交 | 沿用现有格式 `type(scope): emoji Subject` |

开工前先摘录 magpie `LESSONS.md` 里和桌面端相关的条目（Agent 配置的读写和还原、用户级服务、GUI、Windows 路径），写成 `docs/m2/02-lessons.md`。M1 的摘录（[03-lessons.md](../m1/03-lessons.md)）只覆盖了 Daemon，并写明桌面端的条目留到 M2 前再摘。

## 3. 仓库与依赖规则

按 architecture.md §7 补上桌面端的部分：

```
birdie/
├── cmd/
│   └── birdie-desktop/       # 桌面端入口：MyGo 应用，mygo.json 放在这里
├── internal/
│   ├── x/filememo/           # 随 pkg/edit 移植（迁移清单 §2）
│   └── desktop/
│       ├── app/              # 启动、单实例、托盘、通知、正式版和 dev 构建的区分
│       ├── ui/               # 对 Onevra 的封装（desktop/ui）：页面只能用这一层
│       ├── pages/            # 各页面和首次运行向导
│       ├── instances/        # 实例列表、钥匙串、连接与 SSE、兼容性
│       ├── daemonctl/        # 本地 Daemon：服务、安装、升级、卸载
│       ├── localhost/        # 本地 Agent 管理：Agent 抽象、stash、applied、4 个 Agent
│       └── agentdecl/        # Agent 声明的加载、校验、执行引擎（§7.2）
├── locales/                  # ARB 文案：en.json、zh-Hans.json、catalog_gen.go（生成后提交）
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

## 4. 桌面端结构

### 4.1 进程、状态与界面刷新

- 桌面端是一个 MyGo 进程。界面在主线程绘制；连接 Daemon、读写 Agent 配置、运行子进程都在后台 goroutine 里做，结果用 `mygo.RunOnMain` 写回状态，再 `Invalidate`（W14 发现第 5 条）。
- 每个页面的数据来自内存里的状态：页面打开时拉一次，之后由 SSE 事件增量更新（`config.changed` 时重新拉对应的资源，`route`、`usage` 直接追加）。收到 `resync` 时重新拉全部数据。
- W14 观察到窗口不在前台时，后台的更新要过几秒才显示出来。W1 先专门验证 SSE 推送到界面刷新的延迟，不达标就先查清原因，再往下做页面。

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

桌面端的数据放在 MyGo 按 bundle id 给出的应用数据目录里，所以 dev 构建和正式版天然分开。它和 Daemon 的数据目录是两回事：Daemon 的数据目录只有 Daemon 写（D34），桌面端连读都不读，只读 `runtime.json`（§5.4）。

| 文件 | 内容 |
| --- | --- |
| `instances.json` | 实例列表：本地生成的 id、名字、类型（`local` / `remote`）、管理地址、header 名；M3 再加代理认证和推理地址覆盖。管理 header 的值不在这里，在钥匙串 |
| `agents/stash.json` | 每个 Agent 接入前的配置（§7.1） |
| `agents/applied.json` | 每个 Agent 被写入的值，用于检测漂移；同时记录目标实例 id 和签发的 key 的 id |
| `prefs.json` | 界面偏好：主题、语言、上次打开的页面、托盘行为 |

这个目录由 MyGo 的 `App.Path(PathUserData)` 给出（`~/Library/Application Support/<应用名>`、`~/.config/<应用名>`、`%AppData%\<应用名>`），所以 dev 构建和正式版靠不同的应用名分开（§2）。
| `bin/birdied` | 本地 Daemon 实际运行的二进制（§5.1） |
| `logs/desktop.log` | 桌面端日志 |

写入一律走 `internal/x/atomicfile`；读失败、解析失败当作“未知”，不当作“没有”（[03-lessons.md](../m1/03-lessons.md) §1）。stash 读不出来时，Agent 页显示错误，不允许断开，免得用错误的内容覆盖用户的配置。

**钥匙串**：条目名是 `<bundle id>/<实例 id>/admin-header`。Linux 上没有 libsecret 服务时（W14：CI runner 上返回 `errors.ErrUnsupported`），退回到应用数据目录里的 0600 文件，界面上标明“系统钥匙串不可用，管理 header 存在文件里”（§11 第 8 条）。

### 4.4 实例层

- 每个实例一个 `pkg/client`，加一条 SSE 连接：带 `Last-Event-ID` 重连，退避重试，`ping` 超时视为断线。
- 实例状态：`online`、`offline`、`unauthorized`（`401`）、`incompatible`。本地实例遇到 `401` 时，桌面端经控制 socket 执行 `birdied admin-header rotate <设备名>`，把新值存进钥匙串（architecture.md §4.3）。
- 兼容性：`apiVersion` 的主版本不受支持，或缺少桌面端必需的 capability 时，状态为 `incompatible`，页面只显示升级提示；不认识的字段和 capability 忽略（architecture.md §4.2）。
- 设备名：本地实例的管理 header 组名默认用主机名，首次运行向导里可以改。

## 5. 本地 Daemon 管理（`daemonctl`）

### 5.1 二进制放在哪

- 安装包把纯净版 `birdied` 放在应用资源目录（MyGo 的 `PathResources`，`mygo build` 会连同应用一起签名）。
- **服务不直接运行资源目录里的那份**：应用会被移动、被自动更新整个替换。桌面端把它复制到自己的数据目录 `bin/birdied`，服务指向这个固定路径。升级时先停服务，再原子替换这个文件（§5.5）。
- 不放进 Daemon 的数据目录：那里只有 Daemon 写（D34）。

### 5.2 用户级服务

| 平台 | 方式 | 要点 |
| --- | --- | --- |
| macOS | launchd 用户代理（`~/Library/LaunchAgents/<label>.plist`） | `RunAtLoad`、`KeepAlive`（只在异常退出时重启）；W14 已在本机和 CI 验证 |
| Linux | systemd `--user` unit | `Restart=on-failure`；用户登录后启动，不启用 linger |
| Windows | 任务计划，用 XML 定义（`schtasks /Create /XML`），登录时触发 | W14 用 `/SC ONCE` 加 `/Run`，路径带空格时转义困难；正式版改用 XML（W14 发现第 7 条）；失败时重启写在任务设置里 |

服务名是 bundle id 加 `.daemon`：正式版 `io.github.jorben.birdie.daemon`，dev 构建 `io.github.jorben.birdie.dev.daemon`（D33）。服务参数由桌面端写入：`serve --data-dir <目录> --listen 127.0.0.1:<端口> --admin-listen 127.0.0.1:<端口> --log-file <数据目录>/logs/birdied.log`，加上出站代理的环境变量（§5.7）。服务状态以系统的记录为准，不另存一份（参照 magpie `internal/daemon`）。

### 5.3 安装

1. 检查默认端口：正式版 3525 / 3526，dev 构建 3535 / 3536（D33）。被占用就从默认端口往上找空闲的，写进服务参数。
2. 复制 `birdied` 到 `bin/`，写服务定义，启动。
3. 等控制 socket 就绪，再等管理端口的 `/healthz` 返回 200（它在所有状态加载完之后才答话，M1 已保证）。
4. 执行 `birdied admin-header add <设备名>`，把输出的明文存进钥匙串（D17）。明文只经过内存，不写日志。
5. 用这组 header 请求 `/api/v1/info`，在 `instances.json` 里登记本地实例。

任何一步失败都停下，显示原因和日志末尾；已经装上的服务保留，下次打开时从探测这一步继续（§5.4），不会重复安装。

### 5.4 启动时探测

桌面端每次启动，按顺序判断本地实例的状态：

| 状态 | 怎么判断 | 界面 |
| --- | --- | --- |
| 没装 | 系统里没有这个服务 | 首次运行向导，或设置页的“安装本地 Daemon” |
| 装了没运行 | 有服务，没有 `runtime.json`，或 `/healthz` 不通 | “启动”按钮，附日志末尾 |
| 管理 header 失效 | `401` | 自动 `rotate`（§4.4） |
| 需要升级 | `apiVersion` 主版本不受支持，或缺少必需的 capability | 只能升级（§5.5） |
| 有新版本 | 本地 `birdied` 比安装包里的旧，但兼容 | 提示，可以忽略：桌面端发版不逼用户升级（architecture.md §6.1） |
| 自定义构建 | `/api/v1/info` 的 `build` 是 `custom` | 不提示用纯净版升级；只读显示插件列表（§5.5） |
| 正常 | 以上都不是 | — |

管理地址从 `runtime.json` 读：Daemon 每次启动都会写入实际监听的地址。

### 5.5 升级

- **纯净版**：比较 `bin/birdied version --client` 和安装包里那份的版本，安装包里的新就提示升级。升级时：轮询 `/api/v1/concurrency`，等 `inFlight` 和 `queued` 都归零，最多等 60 秒；超时后让用户选“立即重启”或“稍后”（D32）。然后执行 `birdied stop`（§5.8）停掉 Daemon，原子替换 `bin/birdied`，再启动服务，等 `/healthz`。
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

### 5.7 出站代理与日志

- **出站代理**：用户级服务和从 Finder 启动的桌面端都拿不到 shell 里的 `HTTPS_PROXY` 等变量。设置页里填写代理，桌面端写进服务定义的环境变量（`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`），再重启 Daemon。Daemon 仍然只读环境变量（D13）；按 provider 的代理在 provider 编辑器里填（M1 已支持）。
- **日志**：设置页的“查看日志”直接读 `<数据目录>/logs/birdied.log` 的末尾，带搜索和“在文件夹中显示”。只对本地实例提供。

### 5.8 Daemon 侧要补的

| 项 | 内容 | 理由 |
| --- | --- | --- |
| `birdied stop` | 经控制 socket 请 Daemon 优雅退出，和收到 SIGTERM 时一样：等进行中的请求，最多 `--shutdown-timeout` | Windows 上没有别的办法优雅停机；三个平台用同一条路径。这是 architecture.md §2.3 子命令表里没有的，需要确认后同步修改（§11 第 6 条） |
| 机器可读的输出 | `birdied version --client --json`、`birdied admin-header add/rotate --json` | 桌面端解析输出，不靠匹配人看的文字 |
| `apiVersion` 定为 `1.0` | M2 发布前评审一遍 `pkg/api`：桌面端用到的字段齐全、命名一致、错误码稳定；之后按 architecture.md §4.2 只增不改 | M1 计划 §8.4 |
| 桌面端发现的问题 | 开发页面时发现的管理 API 缺口，趁 `0.x` 合入 | M1 计划 §13 的风险“M1 定下的管理 API 不符合桌面端的需要” |

## 6. 页面

### 6.1 页面清单与管理 API 对照

页面划分参照 magpie 的 GUI（迁移清单 §4.2），代码一行不迁。

| 页面 | 内容 | 用到的管理 API |
| --- | --- | --- |
| 首次运行向导 | §6.2 | 下面各页的子集 |
| Agents | 本机发现的 Agent、版本、接入状态、目标实例（M2 固定为本地）、主模型和次要字段、漂移状态；接入、换模型、修复漂移、断开（§7）；每一行标出声明的来源（内置 / 用户目录），非内置的要确认，内容变了要重新确认（§7.2） | `/models`、`/keys`、`/info` |
| Providers | 列表；从预设新建（区域、套餐）；编辑（key 只显示末尾 4 位，不带 `secret` 的保留原值）；按 provider 的代理；测试连接；刷新模型；删除时如果被路由组引用，列出这些组 | `/presets`、`/providers*`、`/providers/{id}/test`、`/providers/{id}/models/refresh` |
| 模型 | 当前实例的全部模型，带目录元数据（上下文窗口、价格、推理档位）；目录的来源和更新 | `/models`、`/catalog`、`/catalog/refresh` |
| 路由组 | 树形展示嵌套；成员拖拽排序；策略（order / rotate / smart）；`auto/*` 只读 | `/groups*` |
| 路由 | 实时的路由 trace 列表和详情（候选、冷却、谁回答的、耗时）；冷却中的 key 及清除；进行中的请求数 | `/routes`、SSE `route`、`/rests`、`/concurrency` |
| 用量 | 按天、模型、provider、key 的汇总图表，时区用本机的；明细表（虚拟化，游标分页）；未计价的记录单独标出 | `/usage/summary`、`/usage/records`、SSE `usage` |
| API Key | 列表（`<设备>/<名字>`、限定的模型、签发设备已移除的标记）；手动签发（给不由桌面端管理的客户端用，明文只显示一次）；吊销 | `/keys*` |
| 设备 | 各组管理 header；为新设备生成一组（明文只显示一次）；轮换；移除时列出这台设备签发的 key，默认勾选“一起吊销”（architecture.md §4.3）；不能移除当前设备自己的那一组 | `/admin-headers*` |
| 设置 | 实例设置（`firstByteTimeout`、用量保留月数）；本地 Daemon（状态、端口、出站代理、日志、重启、升级、卸载）；桌面端（主题、语言、托盘、开机启动桌面端）；关于（版本、`build`、插件列表只读） | `/settings`、`/info`、`/plugins`（只读） |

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
- 错误按 `code` 显示用户能做的下一步，`message` 作为详情（[03-lessons.md](../m1/03-lessons.md) §3：修原因，不只改措辞）。

## 7. 本地 Agent 管理（`localhost`）

### 7.1 核心机制（移植 magpie）

移植 magpie `internal/agent` 的核心（`agent.go`、`agents.go`、`applied.go`、`stash.go`，约 4,400 行）和 `internal/edit`（约 4,100 行，迁移清单 §4.1），机制保持不变：

| 机制 | 内容 |
| --- | --- |
| Agent / Field | 每个 Agent 声明：检测方式（可执行文件、配置目录）、配置文件位置、字段（每个字段有 `Get`、`Set`、可选值）。次要字段默认跟随主模型 |
| stash | 接入前把要改的键的原值存进 `stash.json`，断开时按它还原，不靠猜 |
| applied | 记录写进去的值。之后配置被别的东西改了，就是漂移：`unwired`（birdie 的配置被删了）、`replaced`（地址、key 或模型被换了）、`unreachable`（目标实例连不上，或 key 被吊销） |
| 只改自己的键 | 保格式编辑：保留注释、顺序、缩进、BOM、换行符；只动 birdie 写的键 |
| Notice | Agent 只在启动时读配置的，接入或换模型后提示重启它 |

去掉的部分见迁移清单 §4.2：`Join`、Remote picks、WSL 孪生、大量长尾字段。magpie 的插件 Agent（`agentplug`，JS 插件里的 `connect` 代码）不迁，换成下面的声明（§7.2）。

### 7.2 用声明扩展支持的 Agent

**支持的 Agent 要能扩展，但不能靠在桌面端里加代码。** 桌面端是 MyGo 原生 UI，编译后不能动态加载界面或逻辑代码，而且要签名、公证、打包；一旦某个 Agent 需要桌面端里有专门的代码，用户就得连桌面端一起自己构建，这正是 D27 要避免的事。Daemon 侧的插件（D21、D22）也不行：Daemon 不碰任何 Agent（D2），而且那样一来加一个 Agent 就要重新构建 `birdied`。

**做法：一个 Agent 就是一份声明（纯数据），桌面端有一个通用引擎照着做。** 和 D27 对插件界面的处理同一个思路。声明覆盖「在哪个文件、用哪种格式、把哪些键写成什么」，引擎负责检测、保格式编辑、stash、applied、漂移、还原（§7.1 的机制一律复用）。

```json
{
  "schema": "birdie.agent/v0",
  "id": "example-cli",
  "name": "Example CLI",
  "protocol": "chat",
  "detect": { "bin": ["example"], "dir": ["~/.example"] },
  "config": { "path": "~/.example/config.json", "format": "json", "dirEnv": ["EXAMPLE_HOME"] },
  "fields": [
    { "key": "api.baseUrl", "kind": "endpoint", "value": "{{endpoint}}/v1" },
    { "key": "api.key",     "kind": "secret",   "value": "{{apiKey}}" },
    { "key": "api.model",   "kind": "model",    "value": "{{model}}" },
    { "key": "api.models",  "kind": "modelList", "generator": "modelList", "style": "nameAndContext" }
  ],
  "notice": "restart"
}
```

| 声明里的东西 | 说明 |
| --- | --- |
| `protocol` | `chat` / `responses` / `anthropic` / `gemini`，决定端点后缀（`/v1`、`/v1beta` 还是不带）和模型名的写法 |
| `detect` | 可执行文件名和配置目录，用来判断本机装没装 |
| `config` | 配置文件路径（可以按平台给不同的值）、格式（`json` / `jsonc` / `toml` / `yaml` / `env`）、可以覆盖目录的环境变量名 |
| `fields` | 要写的键（支持 `a.b.c` 这样的路径和 TOML 的表）、`kind`（`endpoint` / `secret` / `model` / `modelList` / `fixed`）、值的模板（`{{endpoint}}`、`{{apiKey}}`、`{{model}}`、`{{instanceName}}`），以及可选的 `follows`（跟随主模型的次要字段） |
| `generator` | 需要算出来的值用具名生成器，生成器实现在 Go 里（见下） |
| `notice` | `restart` 表示改完要重启那个 Agent |

**生成器是固定的一组**，因为有些 Agent 要的不是常量：模型列表（OpenCode 的 `provider.<id>.models`）、Codex 的模型目录（上下文窗口、推理档位）、单独的 env 文件和启动命令（agy）。声明只能引用已有的生成器；需要新生成器的 Agent 要等一个 birdie 版本，这是这套方案明确的边界，写进文档。

**声明从哪里来**：

| 来源 | 说明 |
| --- | --- |
| 内置 | 编在桌面端里（首批 4 个 Agent 就是内置声明，§7.4），随版本更新 |
| 用户目录 | `<桌面端数据目录>/agents/*.agent.json`，放进去并在界面上确认后生效 |
| 社区索引 | M3：从 HTTPS 索引里挑一份下来，确认方式和用户目录一样 |

**安全边界**（这是这套方案的关键，参照 architecture.md §5.3 对「让桌面端照着声明读本机文件」的顾虑）：

- **路径受限**：声明里的路径只能以 `~/`、`${XDG_CONFIG_HOME}`、`${APPDATA}` 或 `config.dirEnv` 里列出的环境变量开头，不能含 `..`；解析（含符号链接）之后必须仍在用户主目录或标准配置目录下。不满足的声明在**加载时**就拒绝，不等到写入时。
- **只碰声明里的键**：引擎只读写 `fields` 列出的键，绝不读整个文件交给别处；文件内容不出本机，也不写进日志。
- **要确认**：非内置的声明第一次出现时要所有者确认，确认框里列出 id、名字、来源、**会动的文件路径和键名**；声明换了版本（内容哈希变了）要再确认一次——它是数据，重新确认确实能挡住变化，这一点和插件按模块确认（D26）不同。
- **密钥单向**：`kind: secret` 的字段只写不读回，漂移检测比较哈希。

**内置的 4 个 Agent 也用这套声明**（生成器在 Go 里）：拿真实的 Agent 把声明的数据模型验证一遍，才敢让别人照着写——和 M1 用一个真实的 Codex 插件原型校验 `pkg/plugin` 是同一个做法。某个 Agent 确实表达不出来时，它保留为 Go 代码，并把缺口记进文档，不硬凑。

声明的类型定义放在 `pkg/agentdecl`（纯数据，和 `pkg/plugin` 无关：那是 Daemon 的插件接口）。桌面端带一个 `--check-agent <文件>`：校验声明、打印解析出来的路径，并试写一遍（dry-run）输出会改哪些行，供写声明的人用，不必开界面。

### 7.3 接入一个 Agent 的步骤

M2 只有本地实例，是 architecture.md §3.1 完整流程的子集：

1. **确认推理地址**：取 `/api/v1/info` 的 `inferenceURL`（本地实例监听具体地址，一定有值），请求它的 `/healthz`，返回的 `instanceId` 必须和管理面一致（D36）。
2. **选模型**：从本地实例的 `/api/v1/models` 实时取，不缓存（D10）。
3. **签发 key**：`POST /keys`，名字是 Agent 的 id，dev 构建加 `-dev`（D33）。
4. **写配置**：stash 原值，写地址、key、模型，记 applied（含目标实例 id 和 key 的 id）。
5. **清理旧 key**：`DELETE /keys?name=<名字>&keep=<新 key 的 id>`，清掉同名的旧 key 和重装留下的孤儿 key。

第 3、4 步失败时，Agent 配置保持不变，已签发的新 key 立即吊销。**换模型**只改模型字段，不换 key。**断开**：按 stash 还原，再吊销 key；Daemon 离线导致吊销失败时，提示用户之后到 API Key 页删除那个 key 的名字。

目标实例上的模型没了（provider 被删、模型下线）时，Agents 页标出“模型已不在实例上”，让用户重新选；不自动换。

### 7.4 首批 4 个 Agent

四个都写成内置声明（§7.2）。第 4 个是 Antigravity CLI（`agy`）：Google 已经用它取代了 Gemini CLI，M1 的真实 Agent 验收也改用了 agy（[08-acceptance.md](../m1/08-acceptance.md) §1），architecture.md §2.2 和迁移清单 §4.2 已同步（§11 第 1 条）。

| Agent | 配置位置 | 写什么 | 协议 | 参照 magpie |
| --- | --- | --- | --- | --- |
| Claude Code | `~/.claude/settings.json`（设了 `CLAUDE_CONFIG_DIR` 时用它）的 `env` | `ANTHROPIC_BASE_URL`（推理地址，不带 `/v1`）、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL`；档位字段 `ANTHROPIC_DEFAULT_OPUS_MODEL`、`_SONNET_`、`_HAIKU_`、`_FABLE_`、`ANTHROPIC_SMALL_FAST_MODEL`、`CLAUDE_CODE_SUBAGENT_MODEL` 默认跟随主模型（不写的话 Claude Code 后台用的 haiku 等模型名在网关上找不到） | Anthropic Messages | `claude.go`；`/etc/claude-code/managed-settings.json` 优先级更高时提示 |
| Codex CLI | `~/.codex/config.toml`（设了 `CODEX_HOME` 时用它） | `model_provider = "birdie"`；`[model_providers.birdie]`：`base_url = <推理地址>/v1`、`wire_api = "responses"`、key 写在 `experimental_bearer_token`（不用 `env_key`：桌面端没法替用户设环境变量）；`model`；模型目录 `model_catalog_json`（上下文窗口、推理档位，取自 `/api/v1/models`） | Responses | `codex.go`、`codexcat` |
| OpenCode | `~/.config/opencode/opencode.json` 或 `.jsonc`（`XDG_CONFIG_HOME`、`OPENCODE_CONFIG_DIR`） | `provider.birdie`：`npm: "@ai-sdk/openai-compatible"`、`options.baseURL = <推理地址>/v1`、`options.apiKey`、`models`（带推理档位）；`model = "birdie/<模型>"` | Chat Completions | `agents.go` 里的 OpenCode 部分 |
| Antigravity CLI（agy） | 只从环境变量读地址和 key（`GOOGLE_GEMINI_BASE_URL`、`GEMINI_API_KEY`），不读 `.env` | 不改用户自己的 `~/.gemini/antigravity-cli/settings.json`：在它旁边写 birdie 自己的 `birdie-settings.json`（`modelProvider: "gemini"`、`model`、`customModelsConfig.customModels`）；key 和地址写进同目录的 0600 文件 `birdie.env`。接入的结果是一条启动命令：`agy --settings <birdie-settings.json> --model <模型>`，环境变量从 `birdie.env` 读；可选在 shell 配置里加一个 `agy` 函数（§11 第 2 条） | Gemini | `agy.go`。magpie 的教训：把 `modelProvider` 写进用户的 `settings.json`，所有 agy 都改用 API key，远程控制等依赖 Google 登录的功能全没了 |

**Codex 断开时的 provider 表**：默认整表删除，做到逐字节还原。magpie 的做法是表一旦写入就保留，因为 Codex 的会话记着 provider 名，表删了之后恢复这些旧会话会报找不到 provider。W8 开工时对照当时的 Codex 版本核实这一点；确实需要保留时，改成保留表、去掉其中的 key，并在 §1.1 第 2 条里注明这是唯一的例外。

每个 Agent 都要有的测试：真实格式的配置 fixture（带注释、BOM、CRLF、空文件、文件不存在、读不出来、配置目录是链接）；接入、换模型、断开之后逐字节比较；漂移的三种状态；用临时 HOME 和各 Agent 的配置目录变量，绝不碰真实目录（迁移清单 §4.1 的 `agentenv`）。

### 7.5 安全边界

- 桌面端不读任何 Agent 的登录信息或凭证文件（D20），只读写上表里的配置键。
- 写进 Agent 配置的 key 是 birdie 自己签发、只对本地实例有效的，可以随时吊销。
- 日志里只记 Agent id、文件路径和改了哪些键，不记值。

## 8. 打包、发布与自动更新

用 MyGo 的 `mygo build`，配置写在 `cmd/birdie-desktop/mygo.json`（用 JSON，不引入 Bun 和 TypeScript）。

| 平台 | 产物 | 说明 |
| --- | --- | --- |
| macOS | `.app` 和 `.dmg`，`darwin/arm64` 和 `darwin/amd64` | Developer ID 签名并公证（§11 第 3 条）；本机构建是 ad hoc 签名 |
| Windows | NSIS 安装包（装在 `%LOCALAPPDATA%\Programs`，不需要管理员权限），amd64 和 arm64 | 不做代码签名（§11 第 3 条），SmartScreen 会拦，文档写明首次打开的方法。NSIS 在 Linux runner 上装（`apt-get install nsis`），不用 Windows runner |
| Linux | `.tar.gz` 加 `install.sh`（装在用户目录，能自动更新）、`.deb`、`.rpm`，amd64 和 arm64 | 依赖 GTK 3、libsecret；推荐依赖 `fonts-noto-cjk` 和 AppIndicator（托盘）。包管理器装的不自动更新，由包管理器升级 |

- **安装包里带 `birdied`**：同版本的纯净版，作为辅助程序放进资源目录，`mygo build` 会一起签名。
- **自动更新**：`mygo keygen` 生成更新签名密钥，公钥写进 `mygo.json` 的 `updates`，私钥只放在 CI secret `MYGO_UPDATER_PRIVATE_KEY` 里；发布到 GitHub Releases。这和系统的代码签名证书无关，Windows 不签名也照常能更新。私钥丢了的话，已经装上的应用就收不到更新，所以要另外离线备份。构建时读不到私钥就直接让 CI 失败：MyGo 在没有私钥时只警告、照样出包，那种包装上之后再也收不到更新。
- **发版 CI**：照 `../litemd/.github/workflows/build.yml` 的结构做，secrets 用同一组名字（§11 第 3 条）。推 `v*` tag 时：先建一个草稿 prerelease，三个平台并行构建（macOS 在 macOS runner 上签名公证，Windows 和 Linux 在 Linux runner 上），`mygo build -upload` 把安装包和更新清单传到草稿，全部成功后发布为 prerelease。prerelease 不会成为 `latest`，已装的应用不会更新到它；验证没问题后手动 `gh release edit <tag> --prerelease=false --latest` 转正。各平台的纯净版 `birdied` 一起上传（D29 的官方产物表）。M1 的 `release check` 继续在同一次推送上跑。
- **macOS 签名的做法**（照 litemd）：workflow 把 `APPLE_CERTIFICATE`（base64 的 `.p12`）导进一个临时钥匙串，签名身份从导进去的证书里按 `APPLE_TEAM_ID` 读出来，`notarytool store-credentials` 存好公证凭据，再把 `MACOS_SIGNING_IDENTITY` 和 `NOTARY_KEYCHAIN` 写进环境让 `mygo.json` 读；跑完删掉临时钥匙串。本机构建读不到这两个变量，就是 ad hoc 签名。
- **版本**：M2 发布时桌面端和 Daemon 用同一个版本号，建议 `v0.2.0`（§11 第 7 条）；Daemon 和桌面端要不要分开发版仍然留到 M3 前决定（architecture.md §9）。
- **体积**：W14 的原型去掉符号表后是 12.9 MB，其中 Onevra 的图标表约 1.2 MB 源码。打包时看一下要不要裁剪。

## 9. 测试策略

| 层次 | 做法 |
| --- | --- |
| `pkg/edit` | 移植 magpie 的测试，加上 BOM、CRLF、注释、空文件的 fixture；三个平台都跑 |
| `localhost` | §7.4 末尾那些；每个 Agent 的 fixture 用真实版本的配置文件 |
| `agentdecl` | 内置声明全部过一遍校验（表驱动）；路径越界的声明（`..`、绝对路径、指向主目录外的环境变量、符号链接逃逸）必须在加载时被拒绝，每种各一个用例；一份只有声明、没有 Go 代码的第三方 Agent 走完接入、换模型、漂移、断开 |
| `daemonctl` | 在三个平台的 CI 上真的安装一个测试用的用户级服务（独立的服务名、端口、数据目录），启动、`stop`、升级替换、卸载，确认不留残余（W14 已经这样做过） |
| 页面 | `ui.Tester` 无窗口渲染和操作（W14 发现第 6 条）：单元测试用假的数据源；`test/desktop` 的集成测试启动从当前代码编出的真实 `birdied`，用 `ui.Tester` 走完首次运行向导和各页面的主要操作。三个平台都在 CI 上跑；截图作为 CI 产物，人看，不做像素比较 |
| 真实窗口 | macOS 上用 `mygo-automation` 跑一遍冒烟（打开、切页面、读元素树）；Windows、Linux 在 W12 实机检查 |
| 真实 Agent | 沿用 M1 的容器做法（`test/manual/agents/`）：加一个只在开发时用的小工具，调用 `localhost` 包把 Agent 接到容器里的 `birdied`，再让 4 个 Agent 各跑一遍“运行、修 bug、再运行”的任务，最后断开并比较配置。这样 Linux 上的配置写入能自动验证；macOS、Windows 在 W12 用真实的 Agent 手动验证 |

测试一律用临时 HOME 和临时的 Agent 配置目录；碰真实用户目录的测试算 bug（[03-lessons.md](../m1/03-lessons.md) §4）。

## 10. 工作分解

“规模”是相对大小（S < M < L < XL），不是工期估计。

| # | 工作包 | 依赖 | 规模 | 主要产出 | 验收 |
| --- | --- | --- | --- | --- | --- |
| W0 | 准备 | — | S | `docs/m2/02-lessons.md`（magpie LESSONS 的桌面端条目）；§3 的目录骨架；新增的依赖规则；第三方依赖登记；桌面端 CI（三个平台编译、`ui.Tester` 测试，Linux runner 装 GTK、CJK 字体） | 空骨架上 CI 全绿；故意让页面直接 import Onevra，依赖测试报出来；`birdied` 的依赖里没有新增的第三方模块 |
| W1 | 外壳与 `desktop/ui` | W0 | M | §4.1、§4.2：应用外壳、侧边栏、主题、`i18n`、字体兜底、单实例、托盘、正式版和 dev 构建的区分；删除 `spike/desktop/` | 中英文切换、浅色深色、1x 和 2x 截图；后台更新到界面刷新的延迟有测量结果；dev 构建和正式版的单实例锁、数据目录互不影响 |
| W2 | `pkg/edit` 与 `filememo` | W0 | M | 移植和测试（§9） | 三个平台上测试全过；BOM、CRLF、注释在编辑后保持不变 |
| W3 | 实例层 | W0 | M | §4.3、§4.4：`instances.json`、钥匙串（含 Linux 的文件兜底）、连接、SSE 重连和 resync、兼容性、`401` 处理 | 集成测试：真实 `birdied` 重启后 SSE 自动恢复并补发或 resync；`apiVersion` 主版本不同时状态为 `incompatible`；钥匙串的值被删后自动 `rotate` 并恢复 |
| W4 | 本地 Daemon 管理 | W3 | L | §5：服务（三个平台）、安装、探测、升级、停止、卸载、出站代理、日志；Daemon 侧的 `birdied stop` 和 `--json` 输出（§5.8） | 三个平台 CI 上：安装、端口被占用时另选、`stop` 时进行中的流正常结束（含 Windows）、升级时等空闲再替换、卸载后不留残余；dev 和正式版两套服务同时运行互不影响；自定义构建不被覆盖 |
| W5 | 页面一 | W1、W3 | L | Providers、模型、API Key、设备、设置（§6.1） | `test/desktop` 里走通每个页面的主要操作；`409` 冲突、离线、`401` 都有对应的界面；密钥只显示一次 |
| W6 | 页面二 | W1、W3 | L | 路由组、路由、用量（§6.1） | 嵌套组的树和拖拽排序；路由页实时出现新的 trace；用量按本机时区汇总，和 `/usage/summary` 的结果一致；明细滚动加载 |
| W7 | Agent 管理核心与声明引擎 | W2、W3 | XL | §7.1、§7.2、§7.3：Agent 抽象、stash、applied、漂移、key 的签发和清理、推理地址核对；`pkg/agentdecl` 的类型、加载与校验、路径限制、生成器、确认流程、`--check-agent` | 用一个测试专用的假 Agent 走完接入、换模型、漂移、断开；断开后逐字节还原；写配置失败时新 key 被吊销；`stash.json` 读不出来时拒绝断开；§9 里 `agentdecl` 那一行的每个越界用例都被加载时拒绝 |
| W8 | 4 个 Agent | W7 | XL | §7.4 的四个 Agent，都写成内置声明，需要的生成器补在引擎里 | 每个 Agent 的 fixture 测试；容器里 4 个 Agent 接入后都完成任务，断开后配置逐字节还原（§9）；某个 Agent 用声明表达不出来时，记下缺口并保留为 Go 代码 |
| W9 | Agents 页与首次运行向导 | W4、W5、W8 | M | §6.1 的 Agents 页（含声明的来源、确认和重新确认）、§6.2 | `test/desktop`：从“没装”开始走完向导，接入一个假 Agent；中途退出后从没做完的那一步继续；用户目录里新放的声明在确认前不出现在列表里，确认框里列出它会动的文件和键 |
| W10 | 卸载与桌面集成收尾 | W4、W8 | S | §5.6 的卸载、托盘菜单（本地 Daemon 状态、打开窗口、退出）、通知（本地 Daemon 意外停止、有新版本） | 卸载后 Agent 配置全部还原、key 被吊销、服务和钥匙串条目被删 |
| W11 | 打包与发布 | W1、W4 | L | §8：`mygo.json`、三个平台的安装包、资源里的 `birdied`、自动更新、发版 CI | 推一个预发布 tag（如 `v0.2.0-rc.1`）：三个平台的安装包都能装上并启动；从上一个预发布版自动更新到新版 |
| W12 | 实机检查与真实 Agent 验收 | 全部 | M | W14 留下的 4 项人工检查：三个平台的系统输入法（拼音候选框的位置和上屏）、Windows 和 Linux 的托盘、Windows 和 Linux 的真实窗口（Windows 11 的 Mica 和自绘标题栏、150% 缩放；Linux 的标题栏、2x、中英混排对齐）、装有 GNOME Keyring 或 KWallet 的 Linux 桌面上的钥匙串；三个平台用真实的 Agent 走完 §1.1 第 1、2 条 | 每一项都有明确结论，写进 `docs/m2/` 的验收笔记。需要用户的 Windows、Linux 机器 |
| W13 | 收尾 | 全部 | M | `apiVersion` 定为 `1.0`（§5.8 的评审）；子系统设计文档；`THIRD_PARTY_NOTICES`；M2 验收笔记；正式发布 | §1.1 七条完成标准全部通过 |

依赖关系：

```
外壳        W0 → W1
编辑        W0 → W2 ─┐
实例        W0 → W3 ─┴→ W7 → W8 ─┬→ W9（还要 W4、W5）
本地 Daemon      W3 → W4 ────────┴→ W10（还要 W4）
页面        W1 + W3 → W5、W6
发布        W1 + W4 → W11
收尾        W0–W11 全部 → W12 → W13
```

- W2、W3、W4 不依赖界面，可以和 W1 同时开始；W4 的 Daemon 侧改动（`birdied stop`、`--json`）最先做。
- W8 里四个 Agent 互相独立，可以逐个完成；建议的顺序是 Claude Code、Codex、OpenCode、agy（agy 的接入形态要等 §11 第 2 条确认）。
- W11 不等页面做完：外壳和 `daemonctl` 能跑之后就搭打包和发版流程，越早发现签名、安装包的问题越好。

**自用节点**：W0–W4 加上 W7 和 W8 里的 Claude Code、Codex 完成后，就能用桌面端装好本地 Daemon、把自己的 Agent 接上去日常使用，之后的工作在真实使用中验证。

## 11. 评审确认的事项（2026-12-06）

| # | 事项 | 结论 | 理由 |
| --- | --- | --- | --- |
| 1 | 首批第 4 个 Agent | 用 Antigravity CLI（agy）替换 Gemini CLI；architecture.md §2.2 和迁移清单 §4.2 同步修改 | Google 已经用 agy 取代 Gemini CLI；M1 的真实 Agent 验收用的就是 agy，链路已经实测走通 |
| 2 | agy 的接入形态 | birdie 自己的 `birdie-settings.json` 加 0600 的 `birdie.env`，接入结果是一条启动命令；在 shell 配置里加 `agy` 函数默认不做，用户勾选才写 | agy 只从环境变量读地址和 key，没法只靠改配置文件接入；改 shell 配置比较侵入，而且要覆盖 zsh、bash、fish、PowerShell |
| 3 | 代码签名 | **照 litemd 的发布 workflow 做，secrets 用同一组名字**（§8）：`MYGO_UPDATER_PRIVATE_KEY`、`APPLE_CERTIFICATE`、`APPLE_CERTIFICATE_PASSWORD`、`APPLE_ID`、`APPLE_TEAM_ID`、`APPLE_APP_SPECIFIC_PASSWORD`。macOS 用 Developer ID 签名并公证；Windows 安装包不做代码签名 | 同一个所有者的证书和流程，已经在 litemd 上跑通；签名身份不单独配置，导入证书后从钥匙串里读出 |
| 4 | Linux 的发布格式 | `.tar.gz` 加 `install.sh`、`.deb`、`.rpm` 三种都发（MyGo 默认） | tar.gz 能自动更新；deb、rpm 方便声明 GTK、libsecret、字体等依赖 |
| 5 | 界面语言与 i18n 方案 | 先上简体中文和英文两套，**用 MyGo 自带的 i18n**（见 §2 的「文案」一行）：`locales/` 下每种语言一个 ARB 文件，`mygo generate` 生成带类型的函数，`mygo i18n check` 校验，加一种语言只是加一个文件 | 不自己造方案：它带 ICU 复数和日期数字格式、伪语言（`en-XA`、`ar-XB`）验布局、库文案的命名空间覆盖，而且 Onevra 自己就是这套 |
| 6 | 新增运维子命令 `birdied stop` | 加；architecture.md §2.3 的子命令表同步修改 | Windows 上没有别的办法优雅停止 Daemon；升级和卸载都要用 |
| 7 | M2 的版本号 | 发布 tag `v0.2.0`，桌面端和 Daemon 同版本；`apiVersion` 定为 `1.0` | M1 用的是 `v0.1.0-rc.1`；`apiVersion` 的定版时间点 M1 计划 §8.4 已经定了 |
| 8 | 钥匙串不可用时 | 退回到应用数据目录里的 0600 文件，界面上标明 | 只发生在没有 libsecret 服务的 Linux 上；本地实例的数据目录本来就对同一用户可读，文件兜底没有降低门槛。不兜底的话这些机器上桌面端不能用 |
| 9 | 关闭窗口时 | 有托盘时关闭窗口只是隐藏，托盘菜单里“退出”才退出桌面端；退出桌面端不影响本地 Daemon | Daemon 是服务，桌面端只是界面；托盘显示本地 Daemon 的状态 |
| 10 | 桌面端开机启动 | 默认关闭，设置页可以打开 | 本地 Daemon 作为服务已经开机启动，Agent 不依赖桌面端 |
| 11 | **支持的 Agent 要能扩展** | 一个 Agent 就是一份声明（纯数据），桌面端有通用引擎照着做；内置的 4 个 Agent 也用这套声明；非内置的声明要确认，路径受限（§7.2）。architecture.md 加一条决策 D37 | 桌面端不能动态加载代码，也不该让用户为了加一个 Agent 自己构建桌面端（D27 的同一个理由）；Daemon 侧插件不行，因为 Daemon 不碰 Agent（D2） |

## 12. 风险

| 风险 | 对策 |
| --- | --- |
| MyGo、Onevra 迭代快，API 变化 | 锁定版本，按固定节奏升级；页面只用 `desktop/ui`，变化只改一层；MIT 许可，必要时 fork |
| 真实窗口的表现和 `ui.Tester` 不一样（Windows 的 Mica 和自绘标题栏、Linux 的托盘和中英混排） | W1 起每个阶段都在 macOS 真实窗口上冒烟；W12 的实机检查不能省，需要用户提供 Windows、Linux 机器 |
| Agent 的配置格式随版本变化（M1 刚遇到 Codex 0.174 改了请求形状） | 每个 Agent 的 fixture 用真实版本的文件，并记录版本；容器里的真实 Agent 验收可以随时重跑；漂移检测能发现配置被 Agent 自己改写 |
| 范围失控：magpie 的 Agent 代码 6.9 万行，长尾功能很多 | 只做 4 个 Agent 的端点、key、模型和必要的次要字段；长尾功能列在 §1.3，不在 M2 里加 |
| Agent 声明的数据模型不够用：4 个内置 Agent 里就有 3 个需要生成器 | 内置的 4 个全部用声明写，先用真实 Agent 把数据模型验一遍（和 M1 用 Codex 原型校验 `pkg/plugin` 同一个做法）；表达不出来的保留为 Go 代码并记下缺口；声明带 `schema` 版本号，改格式时能识别旧声明 |
| 声明让桌面端写用户的文件：恶意或写错的声明可能写到不该写的地方 | 路径在加载时就受限并解析符号链接（§7.2）；非内置声明要确认，确认框里列出会动的文件和键；只读写声明列出的键；§9 里每种越界各有一个用例 |
| 写坏用户的 Agent 配置 | stash 加逐字节还原的测试；读失败当作未知；只改自己的键；所有测试用临时目录 |
| 签名证书没有着落 | §11 第 3 条；未签名的发布照样能装，只是首次打开多一步 |
| 更新签名的私钥丢失 | 私钥放 CI secret，另外离线备份；丢了只能让用户手动重装 |
| Linux 发行版差异（GTK、libsecret、托盘扩展、CJK 字体） | 包里声明依赖；钥匙串兜底（§11 第 8 条）；字体兜底（§4.2）；GNOME 托盘需要 AppIndicator 扩展，写进文档 |
| Windows 上的服务和进程管理（任务计划、优雅停止、路径里的空格） | 任务计划用 XML 定义；停止一律走 `birdied stop`；CI 在 Windows 上真的装服务 |
| 后台更新界面不及时（W14 观察到过） | W1 先测量并查清原因，再做依赖实时推送的路由页 |
