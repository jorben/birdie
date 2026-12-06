# birdie 架构：桌面端 + Daemon

> 状态：M1（Daemon）已完成；M2 计划的两轮评审（2026-12-06、12-07）确认的改动已合入本文：D37、首批 Agent 的第 4 个、`birdied stop`、`apiVersion` 的定版推到 M3、非内置的 Agent 声明按“等同代码”对待。本文只记录当前结论；标了「待决策」的地方需要确认。
> 背景：magpie 的结构分析见 [magpie/](magpie/README.md)；桌面端 UI 选型见 [desktop-ui.md](desktop-ui.md)。magpie 各模块的迁移清单见 [magpie/10-migration-notes.md](magpie/10-migration-notes.md)。

## 0. 已确定的决策

**架构与边界**

| # | 决策 |
| --- | --- |
| D1 | 架构是**桌面端 + Daemon**。桌面端可以连本地 Daemon，也可以连远端实例 |
| D2 | **Daemon 只负责网关核心**；**本地 Agent 的管理归桌面端**，Daemon 不碰任何 Agent |
| D3 | 本地 Daemon 和远端实例是**同一套代码、同一个二进制**，差别只在配置 |
| D4 | Daemon **不提供 Web UI**，唯一的界面是桌面端 |
| D5 | 桌面壳用 **MyGo**，界面用它的原生 UI（纯 Go，GPU 绘制，无 WebView）。组件库定为 **Onevra**（见 [desktop-ui.md](desktop-ui.md)） |
| D6 | **不做独立的客户端 CLI**，理由见 §2.3 |

**实例与网络**

| # | 决策 |
| --- | --- |
| D7 | 桌面端同时管理**本地实例和多个远端实例**（§2.2） |
| D8 | 实例是**单用户多设备**：一个所有者，每台设备一组自己的管理 header（§4.3） |
| D9 | **Agent 可以在实例之间切换**：每个 Agent 先选一个目标实例，再从该实例的模型里选。桌面端**不把多个实例的模型合并成一个列表**（§3.1） |
| D10 | 多实例简化：旧实例上的 API Key 吊销失败只提示，不排队重试；离线实例不能选为目标实例；模型列表只向当前目标实例实时请求，不缓存（§3.1） |
| D11 | **一个 Agent 同一时间只用一个实例**。不整合多个实例：不做“经本地 Daemon 转发”，Daemon 也不把其他实例当作上游 provider（§3.1、§6.3） |
| D12 | 桌面端对每个实例可以配置**过反向代理用的额外 header / Basic Auth**，以及**推理地址覆盖**（§2.2、§4.1） |
| D13 | **Daemon 不处理网络问题**：只提供明文 HTTP，不做 TLS、证书固定、隧道、出口地区检测。HTTPS、对外暴露、防火墙由用户自己解决，例如用 Caddy 反向代理到容器（§4.4）。出站代理只读环境变量，或按 provider 单独指定，不探测系统代理（§6.1） |
| D14 | 管理 API 和推理 API **分开端口**，本地和远端都一样（§4.1） |
| D15 | `birdied` 的两个端口**默认只监听 `127.0.0.1`**，本地和远端相同；对外暴露由部署者显式配置。唯一的例外是官方 Docker 镜像：它用环境变量把容器内的监听地址设为 `0.0.0.0`，暴露范围由端口映射和 compose 网络决定（§4.1、§6.2） |
| D16 | Daemon 对流式响应关闭反向代理缓冲、长时间无输出时发心跳，流式请求在首字节前的等待有上限；日志不记录管理 header 和 API Key（§4.1） |
| D36 | 两个端口都提供免认证的 `GET /healthz`，只返回 `instanceId` 和端口类型，用于连通性检测、服务就绪检测和容器健康检查（§4.1） |
| D37 | **支持的 Agent 用声明扩展**：一个 Agent 就是一份声明（要动的文件、格式、要写的键、值的模板、接入方式），桌面端有一个通用引擎照着做。加一个 Agent 不需要重新构建桌面端，也不经过 Daemon（D2）。声明可以内置、放在用户目录，或（M3）取自社区索引。**非内置的声明按“等同代码”对待**：它能往配置文件里写任意的值，而很多配置值会被当作命令执行，所以要所有者看过风险说明和实际要写的内容后确认，内容变了重新确认；路径限制只是缩小范围（§3.3） |

**认证**

| # | 决策 |
| --- | --- |
| D17 | 管理端口用 **HTTP header 键值**认证：header 名和值由 Daemon 配置，**支持多组**（每台设备一组，可单独撤销），本地和远端同一套。**Daemon 只存哈希**，明文只在生成时出现一次（`birdied admin-header add/rotate` 的标准输出，或 `POST /api/v1/admin-headers` 的响应），不写进文件，也不写进日志；本地实例由桌面端在安装服务时生成，明文存系统钥匙串（§4.3） |
| D18 | 推理端口用 **API Key** 认证（网关 key，由管理 API 签发和吊销，§4.3）。每个 key 归属于签发它的那组管理 header（即设备），清理同名旧 key 只在同一设备内进行 |

**订阅与插件**

| # | 决策 |
| --- | --- |
| D19 | 支持的订阅：**Codex / ChatGPT**（M3）和 **Claude**（订阅桥推迟到 M4，§5.4） |
| D20 | **订阅账号只做独立的新授权**：Daemon 通过插件自己走一遍厂商的登录流程，得到一份和本机 Agent 无关的新会话，本地和远端一样。不导入本机已登录的账号，桌面端不读取任何 Agent 的登录信息或凭证文件（§5.2、§5.3） |
| D21 | **订阅上游以插件形式提供**，可单独开关（§2.4） |
| D22 | 插件采用 **Caddy 式构建**：插件放在各自的仓库（独立 Go module），不在主仓库；构建时用构建工具编进 `birdied` 进程。插件只依赖独立的 `pkg/plugin` 模块（D23）。不移植 pluginrt，不做独立进程插件（§2.4） |
| D23 | **`pkg/plugin` 是独立的 Go module**，单独打 tag，不依赖主仓库。v0 阶段不承诺兼容，M4 用 Claude 订阅桥验证后再发 v1；接口用 Factory + Host 注入，非必需的能力用可选接口（§2.4） |
| D24 | **插件 id 绑定模块路径**：Daemon 在 `Register` 时根据调用者所在的包确定模块，id 冲突时启动失败（§2.4） |
| D25 | **所有插件都按社区插件对待**，包括 birdie 团队自己写的；不分官方和非官方，不做“已认证”标记。**每个插件都标注安全提示**；要求用户确认的只有构建和启用两处，其他位置都是静态标记和说明（§2.5） |
| D26 | **插件按模块路径确认**：新出现的模块要所有者确认后才提供服务；同一模块换版本只提示、不暂停。编进来的插件默认启用，确认是唯一的关口；未确认的插件，Daemon 不调用它的 `Factory`。确认可以在桌面端做，也可以用 `birdied plugins confirm` 或环境变量 `BIRDIE_TRUSTED_PLUGINS`，不依赖桌面端（§2.5） |
| D27 | **插件不需要改桌面端代码**：插件的界面需求全部以数据声明（授权方式、设置项、额度、状态进度），桌面端用通用组件渲染。官方桌面端适用于任何插件组合，用户只需自己构建 Daemon（§2.6） |
| D28 | 首次接入 Claude 账号时，Daemon **自动检测并下载** Claude Code（M4，§5.5） |

**构建、发布与升级**

| # | 决策 |
| --- | --- |
| D29 | **官方只发布纯净版**：官方的 `birdied` 二进制、桌面端安装包里带的 `birdied`、Docker 镜像都不含任何插件。要用订阅的用户自己用 `birdie-build` 构建（§2.4、§2.5） |
| D30 | **构建放进 Dockerfile**：主仓库提供 `build/Dockerfile`，构建所需的 Go 工具链和 `birdie-build` 都在构建镜像里。用户只要有 Docker，就能构建自定义镜像，或者产出任意平台的 `birdied` 二进制（§2.4） |
| D31 | **M3 提供构建向导**：本机有 Docker 时，桌面端代为构建带插件的本地 `birdied` 并替换（§6.1） |
| D32 | 本地 Daemon 升级不做监听 socket 交接，等没有进行中的请求再重启（§6.1） |
| D33 | 桌面端的 bundle id：正式版 **`io.github.jorben.birdie`**，本地 dev 构建 **`io.github.jorben.birdie.dev`**。dev 构建管理一套**独立的本地 Daemon**，和正式版完全隔离；它签发的 API Key 名字后面加 `-dev`（§2.2、§3.1、§6.1） |
| D34 | **Daemon 是数据目录唯一的写入者**：运维子命令类似 docker CLI，只经本机控制 socket（默认 `<data-dir>/birdied.sock`，靠文件权限授权）请 Daemon 执行，从不自己改文件；Daemon 没在运行或没有权限时报对应的错误。Daemon 不监视文件（§2.3、§4.3） |
| D35 | **新授权只有两种方式**：`paste`（用户把浏览器最后停留的回调地址或授权码粘贴到桌面端 / 管理面）和可选的 `device`（设备码）。OAuth 授权码类登录一律用 `paste`；**桌面端不监听任何本机回调端口**，只打开 `https://` 的授权地址（§2.6、§5.2） |

## 1. 与 magpie 的区别

| | magpie | birdie |
| --- | --- | --- |
| 网关跑在哪 | GUI 进程可以自己起网关；也可以 `serve` 或 `daemon` 无头运行 | 只在 Daemon 里，桌面端进程从不起网关 |
| UI 和后端 | 同进程；WebView 加载原生 JS，通过 `/api/*` 通信 | 不同进程；MyGo 原生 UI，通过带版本号的管理 API 通信 |
| Web UI | `magpie web`、App 的浏览器访问 | 没有 |
| 管理远端 | 在窗口里打开远端自己的网页，一次一个 | 同一个桌面端同时管理本地和多个远端实例 |
| 使用远端的模型 | 用 `remote-magpie` provider，本地 magpie 再转发一次 | 每个 Agent 选一个目标实例并直连，可以随时切换到别的实例；多个实例不整合 |
| Agent 接入 | 在 magpie 进程里（GUI、CLI、网关都会做） | 只在桌面端 |
| CLI | 约 60 个子命令，2.8 万行 | 不做客户端 CLI；`birdied` 只有运维用的几个子命令 |
| 认证 | 本机 loopback 上的通用 token `magpie` 不用 key；局域网共享时用网关 key；管理页用一次性运行 key / Passkey | 推理面一律 API Key，管理面一律管理 header，本地也不例外 |
| HTTPS | 内置 TLS、HTTPS、自建 CA 和 mTLS | 不内置，由用户的反向代理负责 |

## 2. 组件

```
┌──────────────────────── 用户电脑 ─────────────────────────┐
│                                                          │
│  ┌────────────── birdie Desktop（MyGo）──────────────┐     │
│  │ 原生 UI（Onevra 组件，经 desktop/ui 封装）           │     │
│  │   │                                               │     │
│  │ 实例管理：实例列表、管理 header（系统钥匙串）          │     │
│  │ 本地 Agent 管理 LocalHost：                         │     │
│  │   发现已装 Agent · 连接/选模型/漂移/断开 · 发现订阅账号 │──写配置──┐
│  │ pkg/client（管理 API 的 Go 客户端）                  │     │    │
│  └──────┬───────────────────────────┬───────────────┘     ▼    │
│         │ 管理 API                   │ 管理 API      Claude Code / │
│         ▼                           │              Codex / …    │
│  ┌── birdied（本地）──┐               │                │推理请求   │
│  │ 127.0.0.1:3525/26 │◀──────────────┼────────────────┘(指向本地时)│
│  └───────────────────┘               │                │          │
└──────────────────────────────────────┼────────────────┼──────────┘
                                       │ 用户自己的反向代理（如 Caddy，可选 HTTPS）
                                       ▼                ▼
                           ┌──── birdied（远端，同一个二进制）────┐
                           │ 推理面 /v1/*     管理面 /api/v1/*   │
                           └────────────────────────────────────┘
                                       │
                              provider / 订阅账号 / 本地模型
```

图中每个 Daemon 都有两个端口：推理面（默认 3525，Agent 连，API Key 认证）和管理面（默认 3526，桌面端连，管理 header 认证），见 §4.1。Daemon 自己只说明文 HTTP，远端的 HTTPS 和对外暴露由用户的反向代理负责（D13）。默认端口特意不用 magpie 的 3425，迁移期间两者可以在同一台机器上并存。

### 2.1 Daemon：`birdied`（网关核心）

| 模块 | 内容（对应 magpie） |
| --- | --- |
| 推理面 | `/v1/chat/completions`、`/v1/responses`、`/v1/messages`（含 `/v1/messages/count_tokens`）、Gemini、`/v1/models`；IR 和协议转换、候选、回退、冷却、亲和、并发（`internal/gateway` 的核心子集） |
| 上游 | provider、key、预设、模型目录、路由组（`internal/provider`、`catalog` 的子集）；订阅账号由插件提供（§2.4、§5），Daemon 负责保存凭证并调用插件 |
| 用量 | 账本和计价（`internal/usage` 的子集） |
| 扩展 | 插件注册表（订阅上游）；路由策略、Masker、观察者等扩展点。都是 Go 接口加编译期注册，**不移植 pluginrt**（§2.4） |
| 管理面 | `/api/v1/*` REST，加上 SSE 事件流 |
| 认证 | 管理 header（管理面）和 API Key（推理面），两套互相独立 |
| 存储 | 数据目录，沿用 magpie 的安全写法（原子 rename、`filelock`、`lastgood`） |

**原则：Daemon 只做网关核心，不碰任何 Agent。** 它不发现 Agent、不改写 Agent 配置、不读 Agent 的登录信息和会话文件。所以 Daemon 跑在哪台机器上行为都一样，代码里也没有任何 Agent 相关的依赖。

**本地和远端是同一份代码（D3）。** 区别只在启动配置：

| | 本地 | 远端 |
| --- | --- | --- |
| 推理面监听 `--listen` | `127.0.0.1:3525`（默认）；被占用时由桌面端安装服务时另选端口（§6.1） | 二进制默认同样是 `127.0.0.1:3525`；官方 Docker 镜像在容器内设为 `0.0.0.0:3525`（D15）。怎么对外开放由用户决定（反向代理、端口映射） |
| 管理面监听 `--admin-listen` | `127.0.0.1:3526`（默认） | 同上 |
| 管理 header | 桌面端安装并启动服务后执行 `birdied admin-header add <设备名>`，把输出的明文存进系统钥匙串（D17） | 部署者执行 `birdied admin-header add <设备名>`（容器里用 `docker compose exec`），或用 `--admin-header` / 环境变量指定；用户把 header 名和值填进桌面端 |
| 实际监听地址 | Daemon 每次启动写入 `<data-dir>/runtime.json`，桌面端从这里读 | 同样会写，但桌面端以用户填写的管理地址为准 |
| HTTPS | 不需要（只有 loopback） | Daemon 不管，由用户的反向代理负责（D13） |
| 数据目录 | `~/.config/birdie`（Windows 是 `%APPDATA%\birdie`） | `--data-dir`，容器里是 `/data` |
| 进程管理 | 桌面端安装成用户级服务 | systemd / Docker |

两种情况走的是同一套鉴权流程（§4.3），代码里没有“本地模式”的分支。

### 2.2 桌面端：`birdie Desktop`

- **原生 UI**：所有页面都用 MyGo `ui` 加 Onevra 组件写成，数据来自当前选中实例的管理 API。页面只调用 birdie 自己的 `desktop/ui` 封装层，不直接调用组件库。
- **实例管理（D7）**：维护实例列表，一个本地实例加任意多个远端实例。每个实例有：
  - 名字、管理地址（用户填写，可以是 `https://` 反向代理地址）；
  - 管理 header 的名和值（值存在系统钥匙串，MyGo 提供 secrets API）。本地实例的这一组由桌面端安装服务时生成，用户不用手填（§4.3）；
  - 可选的**代理认证**（D12）：访问反向代理所需的额外 header（可以多个，例如 Cloudflare Access 的 `CF-Access-Client-Id` 和 `CF-Access-Client-Secret`）或 Basic Auth，值同样存钥匙串。只用于桌面端访问管理面；推理面靠 API Key，不应放在需要额外认证的代理后面，因为 Agent 一般带不了这些 header；
  - 可选的**推理地址覆盖**（D12）：同一个实例从不同网络访问时（局域网、Tailscale、公网），这台设备上的 Agent 用这里填的地址；不填时用实例 `GET /api/v1/info` 返回的 `inferenceURL`（§4.1）。

  桌面端同时和所有实例保持连接（各自一条 SSE），实例列表显示在线状态、版本和兼容性；UI 用“当前实例”切换器决定页面显示哪个实例的数据。
- **Agent 的实例切换**：每个 Agent 先选目标实例，再从该实例的模型里选；不同实例的模型不合并成一个列表（§3.1）。
- **本地 Agent 管理（LocalHost）**：在桌面端进程里直接调用 Go 代码，不经过 Daemon：
  - 发现本机装了哪些 Agent，显示版本；
  - Agent/Field 抽象，Connect / Pick / Drift / Disconnect，用 stash 和 applied 记录改动、断开时还原（移植自 magpie `internal/agent`，首批只接 Claude Code、Codex、Antigravity CLI（agy）、OpenCode；Google 已用 agy 取代 Gemini CLI）；声明之外没有 Agent 专属代码（D37，§3.3）；
  - 保格式编辑（移植自 magpie `internal/edit`）；
  - 为任一实例发起订阅的新授权（唯一的接入方式，D20）：打开本机浏览器，把用户粘贴的回调地址或授权码转给 Daemon；设备码方式则显示用户码（§5.2）；
  - 桌面端不含任何插件专属代码，插件相关的界面都由插件声明的数据生成（§2.6）。
- **桌面集成**：托盘、单实例、通知、自动更新、打包签名，都用 MyGo 自带的能力。
- **bundle id（D33）**：正式版是 `io.github.jorben.birdie`，本地 dev 构建是 `io.github.jorben.birdie.dev`。两者是不同的应用，系统按 bundle id 区分单实例、钥匙串条目和应用设置，所以 dev 构建和正式版可以装在同一台机器上，互不覆盖。本地 Daemon 也各用一套（§6.1）。
- **本地 Daemon 的管理**：安装、启动、升级本地 `birdied`；本机有 Docker 时，可以用构建向导生成带插件的 `birdied`（D31，§6.1）。

### 2.3 不做独立的客户端 CLI（D6）

CLI 不是核心，可以去掉：

- 管理操作都可以在桌面端完成；需要脚本化时，直接用 HTTP 调管理 API（带上管理 header 即可）。
- 本地 Agent 管理归桌面端（D2），不需要命令行版本。
- 去掉后，客户端少一个要维护的入口，也不用再给 magpie 约 60 个子命令找对应。

`birdied` 二进制自己保留几个**运维子命令**。这些是 Daemon 的启动参数，不是客户端：

| 子命令 | 作用 |
| --- | --- |
| `birdied serve` | 启动（默认） |
| `birdied admin-header list\|add <name>\|remove <name>\|rotate <name>` | 管理各组管理 header（设备丢失时 remove 那一组，其他设备不受影响；加 `--revoke-keys` 时连同这台设备签发的 API Key 一起吊销，§4.3）。`add` 和 `rotate` 把新值输出到标准输出，只显示这一次；文件里只存哈希（D17） |
| `birdied plugins list\|confirm <module>@<version>` | 列出编进来的插件和确认状态；在服务器上直接确认插件，不需要桌面端（D26，§2.5） |
| `birdied stop` | 请 Daemon 优雅退出：和收到 SIGTERM 一样，等进行中的请求做完。桌面端升级和卸载本地 Daemon 时用它；Windows 上没有别的办法优雅停机 |
| `birdied version` | 版本和 API 版本 |

这些子命令不需要管理 header（D34）：做法类似 docker CLI，它们经本机控制 socket 请正在运行的 Daemon 执行，改动立即生效，自己从不读写数据文件；Daemon 没在运行或没有权限时报错（`birdied version` 的本地部分除外）。控制 socket 的权限是 0600，能连上它的只有同一系统用户，这些人本来就能读写数据目录。不走管理 API，是因为第一组管理 header 还不存在时没法认证。

代价：没有桌面的服务器上的 Agent，birdie 不会自动接入，需要用户手动把网关地址和 key 写进 Agent 配置。日后有需求时，可以把 LocalHost 包装成一个小 CLI，代码可以直接复用。

### 2.4 插件（D21、D22）：不用 pluginrt，用 Caddy 式构建

**插件支持不依赖 pluginrt。** magpie 有两套东西都叫“插件”，容易混：

| | 是什么 | birdie 是否需要 |
| --- | --- | --- |
| magpie `pluginrt` | 内置功能模块的**运行时开关**：Requires/Provides 依赖图、InUse（在用就关不掉）、Reconcile、设置 schema、窗口槽位。主要服务于“窗口里隐藏页面” | 不需要。birdie 的 UI 是独立的桌面端，Daemon 没有页面要挂；依赖图和 InUse 是为“功能很多、还要能关”准备的 |
| magpie 订阅插件 | 社区的 OpenCode 插件（npm 包），跑在 Bun 子进程里，负责登录、刷新、列模型、发请求、查额度 | 需要“订阅上游可插拔”这个能力，但不必用 Bun 和 OpenCode 生态 |

birdie 订阅插件的做法（D22，参照 Caddy 的模块和 xcaddy）：

**1. 插件接口在独立模块 `pkg/plugin` 里（D23）。** 它放在主仓库的 `pkg/plugin` 目录，但有自己的 `go.mod`，单独打 tag（形如 `pkg/plugin/v0.3.0`），不依赖主仓库的任何包。这样：

- 插件 API 的版本和 birdie 的发版（包括桌面端）脱钩，桌面端发版不会牵动插件；
- 插件的模块图里没有 MyGo、Onevra 这些桌面端依赖；插件仓库的 `go.mod` 也不必跟着主仓库要求 Go 1.27.3（最终构建 `birdied` 时仍用主仓库要求的工具链）；
- 主仓库开发时用 `go.work` 指向本地目录，不在 `go.mod` 里写 `replace`：带 `replace` 的模块没法用 `go install …@版本` 安装（`build/Dockerfile` 就是这样装 `birdie-build` 的），把它当依赖的构建也会忽略这条 `replace`（M1 计划 §9.4）。

接口覆盖订阅上游要做的所有事，宿主能力通过 `Host` 注入：

```go
// 模块 github.com/jorben/birdie/pkg/plugin
type Factory func(h Host) (Plugin, error)

func Register(id string, f Factory) // 插件在 init() 里调用；id 和插件所在模块绑定（D24）

type Host interface {
    DataDir() string                          // 该插件专属的数据目录
    Logger() *slog.Logger                     // 输出时已过滤凭证（D16）
    HTTPClient() *http.Client                 // 遵循 HTTPS_PROXY 等环境变量
    Settings(account string) Settings         // 账号设置，schema 由 Info 声明（§2.6）
    Progress(account string, p decl.Progress) // 推送 SSE plugin.progress
}

// Credential 由 Daemon 加密保管，每次调用时传给插件
type Credential struct {
    Account      string    // Daemon 分配的账号 id，由 Daemon 填写；插件用它调用 Host.Settings / Host.Progress
    Subject      string    // 厂商一侧稳定的账号标识（如用户 id），插件在 Finish 里填写；Daemon 据此判断是不是同一个账号
    Display      string    // 显示名（如邮箱）
    Data         []byte    // 插件自己定义的内容（token 等），Daemon 不解析
    RefreshAfter time.Time // 插件建议的下次刷新时间；Daemon 过了它或遇到 401 时才调用 Refresh，零值表示只在 401 时刷新
}

type Plugin interface {
    Info() Info                                                      // 名称、版本、协议，以及给桌面端的界面声明（§2.6）
    Authorize(ctx context.Context, method string) (AuthStart, error) // 开始新授权（§5.2）
    // input：paste 方式是用户粘贴的原文（回调地址或授权码）；device 方式为空，插件在里面轮询厂商直到完成或超时
    Finish(ctx context.Context, authID, input string) (Credential, error)
    Refresh(ctx context.Context, c Credential) (Credential, error)
    Models(ctx context.Context, c Credential) ([]Model, error)
    Do(ctx context.Context, c Credential, req *Request) (*http.Response, error)
}

// 可选能力：Daemon 用类型断言检测，没实现就不显示对应功能
type Quoter interface {
    Quota(ctx context.Context, c Credential) (decl.Quota, error)
}
type SessionAware interface{ /* M4 设计 Claude 订阅桥时确定（§5.4） */ }
```

凭证由 Daemon 统一保管，插件不自己保存：

- 账号按（插件 id，`Subject`）识别：`Finish` 返回的 `Subject` 和已有账号相同时，更新那个账号的凭证，不新建。重新授权就是这样完成的（§5.2）。
- 同一账号的 `Refresh` 由 Daemon 串行执行（single-flight）；新凭证原子写盘之后才用于后续请求，避免 refresh token 轮换时丢失。
- `Do` 返回 `plugin.ErrUnauthorized` 时，Daemon 刷新一次再重试；只有在还没向客户端写出响应时才重试。
- 其他错误用 `pkg/plugin` 里的统一错误类型（需要重新授权、额度用完、厂商拒绝……），桌面端据此显示（§2.6）。

**版本策略**：`pkg/plugin` 在 v0 阶段不承诺兼容。M1 用一个真实的 Codex 插件原型（私有，不发布）校验接口；M4 的 Claude 订阅桥确定 `SessionAware` 之后再发 v1。v1 起按语义化版本，同一主版本内只加不改。

**插件只依赖 `pkg/plugin` 模块。** 主仓库的 `internal/` 由 Go 编译器挡住；主仓库其他的 `pkg/` 包虽然能 import，但 `birdie-build` 会检查插件的依赖图，出现主仓库模块就报错。

**2. 每个插件是一个独立仓库、独立的 Go module**，例如 `github.com/<org>/birdie-plugin-codex`，`go.mod` 只依赖 `pkg/plugin` 模块的某个版本，在 `init()` 里 `plugin.Register(...)`。主仓库里没有任何订阅代码。

**3. 构建工具 `birdie-build`（对应 xcaddy）把插件编进 `birdied`**：

```sh
birdie-build \
  --birdie v0.4.0 \
  --with github.com/<org>/birdie-plugin-codex@v0.3.1 \
  --with github.com/<org>/birdie-plugin-claude=../birdie-plugin-claude   # 本地开发用 replace
```

每个插件用一个 `--with`（可以重复）。在终端里运行时会列出插件并要求确认；非交互环境（Docker、CI）必须加 `--accept-community-plugins=yes`，否则直接失败（§2.5）。构建前还会检查：插件的依赖图里不能有主仓库模块；插件要求的 `pkg/plugin` 版本必须和 `--birdie` 兼容（见下面的约束表）。

它在临时目录生成一个 `go.mod` 和下面这个 `main.go`，然后 `go build`：

```go
package main

import (
    "github.com/jorben/birdie/pkg/birdied"
    _ "github.com/<org>/birdie-plugin-codex"
    _ "github.com/<org>/birdie-plugin-claude"
)

func main() { birdied.Main() }
```

所以主仓库要把 Daemon 的入口暴露成公开函数 `pkg/birdied.Main()`；主仓库自己的 `cmd/birdied` 也只是调用它，编出来的是不带任何插件的干净版本。`birdie-build` 放在主仓库的 `cmd/birdie-build`，几百行，本质是“生成 main.go + `go mod tidy` + `go build`”，也可以直接手写这两个文件来构建。

**4. 发布（D29）**：官方产物一律是纯净版，就是主仓库 `cmd/birdied` 直接编出来的二进制，不经过 `birdie-build`，不含任何插件：

| 官方产物 | 内容 |
| --- | --- |
| `birdied` 二进制（各平台） | 纯净版 |
| 桌面端安装包 | 桌面端 + 纯净版 `birdied` |
| Docker 镜像 | 纯净版 |

要用订阅的用户自己构建，得到自定义的 `birdied`。纯净版可以直接用 `go version -m birdied` 核对：依赖里没有任何插件模块。

**构建方式（D30）**：推荐用 Docker，本机不需要装 Go。

| 方式 | 需要 | 产出 |
| --- | --- | --- |
| A. Docker → 镜像 | Docker（BuildKit） | 自定义 `birdied` 镜像，用于远端部署 |
| B. Docker → 本机二进制 | Docker（BuildKit） | 任意平台的 `birdied` 二进制（macOS / Windows / Linux），用于本地实例或不用容器的服务器 |
| C. 本机 Go | Go 1.27.x | 直接运行 `birdie-build` |

主仓库提供 `build/Dockerfile`，三个阶段：`build` 阶段基于固定版本的 Go 镜像，安装指定版本的 `birdie-build` 并编译；`bin` 阶段是 `scratch`，只放二进制，给方式 B 导出；最后的默认阶段是运行镜像，给方式 A。

```dockerfile
# build/Dockerfile（示意）
ARG GO_IMAGE=golang:1.27.3-bookworm
# 构建阶段跑在构建机自己的架构上，靠 Go 交叉编译产出目标平台的二进制
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
# 目标平台由 BuildKit 填入（docker build --platform，默认是构建机的平台）
ARG TARGETOS
ARG TARGETARCH
# BIRDIE_VERSION 可以不填：默认取 build/VERSION（发布时写入，和 tag 一致）
ARG BIRDIE_VERSION=""
# PLUGINS：空格分隔的 module@version；非空时 ACCEPT_COMMUNITY_PLUGINS 必须为 yes
ARG PLUGINS=""
ARG ACCEPT_COMMUNITY_PLUGINS=""
# 不填时跟随目标平台；方式 B 导出其他系统的二进制时才需要指定
ARG GOOS=""
ARG GOARCH=""
COPY VERSION /src/VERSION
RUN set -eu; \
    TAG="$(cat /src/VERSION)"; V="${BIRDIE_VERSION:-$TAG}"; \
    if [ "$V" != "$TAG" ]; then echo "BIRDIE_VERSION=$V 和构建上下文的版本 $TAG 不一致" >&2; exit 1; fi; \
    env -u GOOS -u GOARCH go install "github.com/jorben/birdie/cmd/birdie-build@$V"; \
    WITH=""; for p in $PLUGINS; do WITH="$WITH --with $p"; done; \
    GOOS="${GOOS:-$TARGETOS}" GOARCH="${GOARCH:-$TARGETARCH}" CGO_ENABLED=0 \
      birdie-build --birdie "$V" $WITH \
      --accept-community-plugins="$ACCEPT_COMMUNITY_PLUGINS" \
      --out /out/birdied

FROM scratch AS bin
COPY --from=build /out/ /

# 运行镜像：带 libc 和 ca-certificates，claude 插件要运行外部程序
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/birdied /usr/local/bin/birdied
# 容器内的 127.0.0.1 从容器外访问不到，所以镜像改为监听 0.0.0.0（D15）
ENV BIRDIE_LISTEN=0.0.0.0:3525 BIRDIE_ADMIN_LISTEN=0.0.0.0:3526
# 数据目录用环境变量指定：docker compose exec 进来执行的运维子命令读到同一个值，才找得到 Daemon。
# 控制 socket 放在容器自己的文件系统里，不放进挂载卷（有些挂载方式不支持 Unix socket）
ENV BIRDIE_DATA_DIR=/data BIRDIE_CONTROL_SOCKET=/run/birdied/birdied.sock
RUN mkdir -p -m 0700 /run/birdied
VOLUME /data
ENTRYPOINT ["birdied", "serve"]
```

```sh
# A. 构建镜像（构建上下文直接用主仓库的 git 地址，不用 clone；版本取自该 tag 的 build/VERSION）
docker build -t my/birdied:0.4.0 \
  --build-arg PLUGINS="github.com/someone/birdie-plugin-codex@v0.3.1" \
  --build-arg ACCEPT_COMMUNITY_PLUGINS=yes \
  "https://github.com/jorben/birdie.git#v0.4.0:build"

# B. 产出 Apple 芯片 Mac 上用的二进制，写到 ./out/birdied
docker build --target bin --output type=local,dest=./out \
  --build-arg GOOS=darwin --build-arg GOARCH=arm64 \
  --build-arg PLUGINS="..." \
  --build-arg ACCEPT_COMMUNITY_PLUGINS=yes \
  "https://github.com/jorben/birdie.git#v0.4.0:build"
```

要点：

- **安全提示在 Docker 里同样生效**：构建不能交互确认，所以 `PLUGINS` 非空而 `ACCEPT_COMMUNITY_PLUGINS` 不是 `yes` 时，`birdie-build` 打印风险说明和插件列表后直接失败。提示也会出现在构建日志里。`PLUGINS` 为空时构建出纯净版。
- **版本一致**：`BIRDIE_VERSION` 可以不填，默认取构建上下文（tag）里的 `build/VERSION`；填了但和它不一致时构建失败，避免 Dockerfile 和 `birdie-build` 来自不同版本。
- **跨平台靠 Go 交叉编译**，所以 Daemon 核心和每个插件都必须是纯 Go（`CGO_ENABLED=0`）。这条加进插件约束，`plugintest` 里检查。安装 `birdie-build` 时去掉 `GOOS`/`GOARCH`（`env -u`），保证构建工具本身能在构建容器里运行，交叉编译只作用于最终的 `birdied`。
- **镜像的架构跟随目标平台**：方式 A 的镜像架构由 `docker build --platform` 决定，默认是构建机自己的架构；`GOOS`/`GOARCH` 不填时取同一个目标平台。所以在 ARM 主机（Apple 芯片的 Mac、ARM 的 NAS）上直接构建，得到的是 arm64 镜像和 arm64 二进制，不会把 amd64 二进制装进 arm64 镜像。这依赖 BuildKit 提供的 `TARGETOS`/`TARGETARCH`。
- **方式 B 产出的 macOS / Windows 二进制没有签名**。在本机生成的文件不带“来自网络”的标记，本地运行一般不受 Gatekeeper / SmartScreen 拦截；但拷到别的机器上可能会被拦。
- **网络和私有仓库**：构建时要从 Go 模块代理下载插件，可以用 `--build-arg GOPROXY=...` 换代理；私有插件仓库用 BuildKit 的 `--secret` 传 git 凭证，不写进镜像。
- **可复现**：`GO_IMAGE` 和 `BIRDIE_VERSION` 固定、插件写明版本时，同样的参数构建出同样的依赖；插件的模块和校验和仍然嵌在二进制里（`go version -m`）。

**5. 运行时开关**：编进来的插件默认启用，Daemon 只记录被关掉的那些，管理 API `GET/PUT /api/v1/plugins`。关掉后，它的账号保留，但模型不再列出，请求返回 404。`GET /api/v1/info` 返回 `build`（`official` 表示纯净版，`custom` 表示 `birdie-build` 构建）和 `plugins`：每个编进来的插件的模块路径、版本和校验和。这些信息由 Daemon 用 `runtime/debug.ReadBuildInfo()` 从自身二进制里读出，不是插件自己报的。**插件 id 也绑定到模块（D24）**：`Register` 时 Daemon 用 `runtime.Caller` 取得调用者的包路径，按最长前缀匹配到 BuildInfo 里的模块，记下“id → 模块路径”；两个模块注册同一个 id 时启动失败，并列出这两个模块。这样插件既不能冒充别的模块，也不能抢占别的插件的 id。桌面端只显示实际存在的插件。

**要守住的约束：**

| 约束 | 做法 |
| --- | --- |
| 插件和主仓库的版本兼容 | `pkg/plugin` 是独立模块（D23）。v0 阶段：插件要求的 `pkg/plugin` 次版本必须和 `--birdie` 所用的一致；v1 起按语义化版本，主版本不同、或插件要求的次版本比 `--birdie` 所用的新时，`birdie-build` 报错并说明要换哪个版本 |
| 可复现构建 | `birdie-build` 把生成的 `go.mod`/`go.sum` 留在输出目录；模块版本和校验和也嵌在二进制里，`go version -m` 可查 |
| 插件行为一致 | 主仓库提供 `pkg/plugin/plugintest`：一组所有插件都要通过的测试（授权、刷新、列模型、流式请求、错误映射），用假的厂商服务器跑，参照 magpie 的 parity 测试 |
| 纯 Go | Daemon 核心和插件都不用 cgo（`CGO_ENABLED=0`），才能在 Docker 里交叉编译到所有平台（D30） |
| 插件出错不拖垮 Daemon | 调用插件的地方统一 `recover`，panic 记日志并把该账号标成错误，其他请求照常 |
| 其他扩展点 | 路由策略、Masker、观察者暂时只在主仓库内部用 Go 接口实现；有外部需求时再按同样方式挪到 `pkg/` |

**没有采用的做法**：主仓库 `plugins/` 加 build tag（订阅代码会留在主仓库）；独立进程插件（要设计协议、管理进程、处理流式转发）；Go 标准库 `plugin` 包（不支持 Windows，要求工具链和依赖版本完全一致）。Caddy 式的代价是要维护构建工具，用订阅的用户要自己构建。

### 2.5 社区插件与安全提示（D25）

所有插件都是社区插件，birdie 团队自己写的（比如 `birdie-plugin-codex`）也一样：放在独立仓库，按同样的方式构建、同样的提示，没有“官方插件”“已认证”这类区别。主仓库不维护插件列表，也不审核插件。

**为什么每个插件都要提示**：插件编进 `birdied` 进程，和 Daemon 有完全相同的权限。`pkg/plugin` 只限制了插件“该调用什么”，限制不了它“能做什么”。一个插件可以：

- 读到所有经过 Daemon 的请求和回复内容；
- 读到 Daemon 保存的所有凭证（provider key、订阅 token），以及数据目录里的任何文件；
- 任意联网、启动进程；
- 以用户的订阅账号调用厂商接口，这可能违反厂商条款，导致账号被封。

**提示出现在这些地方（D25）**：要求确认的只有两处，其余都是静态标记，避免用户习惯性地点“确认”。

| 位置 | 形式 | 内容 |
| --- | --- | --- |
| `birdie-build` 构建时（含桌面端的构建向导） | **确认** | 列出每个要编进来的模块路径和版本，打印上面这段风险说明。终端里交互确认；非交互环境必须带 `--accept-community-plugins=yes`，否则失败 |
| 新插件确认时（确认后才开始服务，见下文） | **确认** | 风险说明 + 模块路径和版本。在桌面端的确认框里确认，或在服务器上用 `birdied plugins confirm` / `BIRDIE_TRUSTED_PLUGINS`（见下文） |
| `birdied` 启动日志 | 静态 | `build=custom`，逐个列出插件的模块路径、版本、校验和和确认状态 |
| 桌面端实例列表 | 静态 | 自定义构建的实例显示“含社区插件 N 个” |
| 桌面端插件页 | 静态 | 每个插件常驻“社区插件”标记，展示风险说明全文、模块路径、版本、校验和、仓库链接（从模块路径推出） |
| 新授权界面 | 静态 | 一段说明：凭证将交给该插件处理；远端实例另外说明数据中心 IP 更容易触发厂商风控。不单独弹确认框 |

**插件按模块路径确认（D26）。** Daemon 为每个插件 id 记录被确认时的模块路径和版本：

- **新出现的模块**（第一次编进来，或者同一个 id 换成了别的模块，比如某个 fork）：状态是 `unconfirmed`，不加载账号、不列模型。请求返回明确的错误 `plugin_unconfirmed`，不是笼统的 404；启动日志里也有提示。
- **确认方式**，三种等价：
  - 桌面端：所有者看过提示后确认（`PUT /api/v1/plugins/{id}`，请求里带上要确认的模块路径和版本，防止确认的和实际运行的不是同一个）；
  - 服务器上：`birdied plugins confirm <module>@<version>`；
  - 部署配置：环境变量 `BIRDIE_TRUSTED_PLUGINS="module@version ..."`（版本写 `*` 表示信任该模块的任意版本），适合用 CI 重建镜像的远端。能改部署配置的人本来就能换掉二进制，所以这种方式没有降低门槛。
- **同一个模块换了版本**：继续服务，不暂停。Daemon 记下新版本，启动日志打印“v0.3.1 → v0.4.0”，桌面端插件页显示同样的提示和仓库链接。理由：插件代码在进程启动时就已经加载（`init()` 已经执行），重新确认挡不住恶意代码；暂停反而会让无人值守的远端在重建镜像后静默停服。

**确认和启用是两个独立的状态。** 确认回答的是“所有者是否同意这个模块接触账号”，启用是日常的开关（§2.4 第 5 点）：

- 编进来的插件默认启用，所以确认是唯一的关口。用 `BIRDIE_TRUSTED_PLUGINS` 确认的插件在 Daemon 启动后直接提供服务，不需要再有人调用管理 API，无人值守的远端才成立。
- 未确认的插件，Daemon 不调用它的 `Factory`，也就读不到 `Info()`。`GET /api/v1/plugins` 对它只返回取自 BuildInfo 的模块路径、版本和校验和，确认框里显示的也是这些；名称、图标等插件自己声明的内容，确认之后才读取和显示。
- 已确认但被关掉的插件：账号保留，模型不列出，请求返回 404。

这样，即使有人替用户构建了一个带插件的 `birdied`，新插件也要等所有者本人确认后才会接触到账号。不过“未确认”只能挡住正常的调用路径，挡不住恶意代码，这一点也写进提示里：**只构建你信任的插件**。

### 2.6 插件与桌面端：声明式界面（D27）

**问题**：如果某个插件需要桌面端里有专门的代码（比如一个专属设置页，或者知道去哪里读本机 Agent 的登录），那用户就得连桌面端一起自己构建。而桌面端是 MyGo 原生 UI，编译后没法动态加载界面代码，构建和签名都比 Daemon 麻烦得多。

**做法：桌面端完全不认识具体插件，插件需要的界面都用数据描述**，经 `GET /api/v1/plugins` 交给桌面端，由通用组件渲染。桌面端不监听任何授权回调端口（D35），没有任何厂商相关的硬编码。

| 插件的界面需求 | 插件声明什么 | 桌面端怎么处理 |
| --- | --- | --- |
| 基本信息 | 名称、描述、图标（SVG，限制大小）、仓库地址 | 插件页和 provider 列表里显示。图标只当作静态矢量图渲染，不加载外部引用，不执行脚本；文字按纯文本显示 |
| 新授权 | 授权方式列表，每种是两类之一（D35）：`paste`（用户粘贴回调地址或授权码）、`device`（设备码，可选）；加一段说明文字 | 两类各有一套通用流程（§5.2）。授权地址只接受 `https://`，打开浏览器前显示域名。插件声明了桌面端不认识的类型时，提示“需要更新桌面端” |
| 账号设置 | 设置项的 schema：字段名、类型（字符串 / 数字 / 布尔 / 枚举 / 密文）、默认值、说明、校验范围 | 用 Onevra 的 Settings / 表单组件自动生成；值保存在 Daemon，密文字段只写不回显 |
| 额度 | 统一的 `Quota` 结构（插件实现了可选接口 `Quoter` 才有）：若干窗口，每个窗口有名称、已用比例或数量、重置时间 | 通用的额度卡片和图表 |
| 后台任务进度 | 账号状态 + 通用进度事件（标题、百分比、说明文字），经 SSE `plugin.progress` 推送 | 通用进度条；例如 Claude 插件下载 Claude Code（§5.5） |
| 错误 | 统一错误码（需要重新授权、额度用完、厂商拒绝……）+ 原文 | 通用提示，带“重新授权”等按钮 |

**明确不支持**：插件自带界面页面、自定义组件、在桌面端执行代码。所有插件只能用上表这几种声明。需要新的界面能力时，在主仓库加一种新的声明类型，桌面端和 Daemon 一起升级，并通过 `apiVersion` 和 `capabilities` 协商。

**守住边界**：声明类型放在 `pkg/plugin` 模块里的纯数据子包 `pkg/plugin/decl`，`pkg/api` 直接引用。桌面端（`internal/desktop`）只依赖 `pkg/api` 和 `decl`，不 import `pkg/plugin` 本身，更不 import 任何插件，这条用依赖测试守住。

**结论**：按这套设计，插件只影响 Daemon；桌面端既不含插件专属代码，也不读取任何凭证文件。用户只需自己构建 `birdied`（§2.4 的方式 A/B/C），官方桌面端适用于任何插件组合。

## 3. 两个关键区分

### 3.1 Agent 在实例之间切换（D9、D11）

**每个 Agent 有一个目标实例，先选实例，再选模型。** 桌面端不把多个实例的模型合并成一个列表，Daemon 也不把其他实例当作上游 provider（D11）。

- Agents 页每一行有两个选择：
  1. **实例**：下拉列出所有已添加的实例和它们的在线状态。离线实例不能选（D10）。
  2. **模型**：只列出目标实例的模型，例如 `deepseek/deepseek-v4-pro`、`group/daily`。列表打开时实时请求该实例的 `GET /api/v1/models`，不缓存（D10）。
- 把 Agent 切到另一个实例时，桌面端按顺序：
  1. 确认新实例的推理地址从本机能连通。地址优先用本机为该实例填写的推理地址覆盖，没有就用 `/api/v1/info` 的 `inferenceURL`（D12）；请求这个地址的 `GET /healthz`（免认证，D36），返回的 `instanceId` 和该实例管理面 `/api/v1/info` 里的一致才算连通。连不通（例如远端推理端口还在默认的 `127.0.0.1`，或反向代理没配好），或者答话的不是这个实例（地址填错、那个端口上是别的服务），都拒绝并说明原因，这样 API Key 不会被写给别的服务。桌面端只做检测，不替用户解决网络问题（D13）；
  2. 用户从新实例的模型列表里选主模型；
  3. 在新实例上为这个 Agent 签发 API Key。key 归属于签发它的设备，也就是这次请求所用的那组管理 header，由 Daemon 从认证信息里取，不由桌面端自报（§4.3）。key 的名字是 Agent 名，桌面端的 dev 构建在后面加 `-dev`（D33），这样 dev 构建清理旧 key 时不会把正式版签的吊销掉；界面上显示为 `<设备>/<Agent>`。这一步只签新的，不动同名的旧 key：在同一个实例上重新接入时，Agent 手里正拿着它，要等新配置写成功后再清理；
  4. 改写 Agent 的 base URL、key 和主模型（stash / applied 照常记录）。次要字段（如 Claude Code 的 opus / sonnet / haiku 档位、子 Agent 模型）重置为“跟随主模型”，并提示用户在新实例里重新选择；
  5. 清理旧 key。先在新实例上吊销本设备名下同名的其他 key（§4.3），桌面端重装或状态丢失后留下的孤儿 key 也在这一步清掉；没清成的，下次签发后会再清一次。再吊销旧实例上的那个 key，吊销失败（例如旧实例离线）只在界面上提示，列出那个 key 的名字，由用户之后到该实例的 key 列表里手动删除，不排队重试（D10）。

  第 2 步前取消，或者第 3、4 步失败时，Agent 配置保持不变；已经签发的新 key 立即吊销。这时旧 key 还没有被动过，Agent 照常可用。
- 不同的 Agent 可以用不同的实例：比如 Claude Code 走远端 NAS，Codex 走本机。
- 目标实例离线时，Agent 配置不变（它的请求会失败），Agents 页标出“目标实例离线”；用户可以手动切到别的在线实例，桌面端不自动切换。

**限制：一个 Agent 同一时间只用一个实例（D11）。** 一个 Agent 只有一个 base URL（如 Claude Code 的 `ANTHROPIC_BASE_URL`），所以它的所有模型字段（主模型和次要字段）都从目标实例里选。要用另一个实例的模型，就把整个 Agent 切过去。

**“正在查看的实例”和 Agent 的目标实例互不影响。** UI 切到哪个实例看用量、改路由组，都不会改变任何 Agent；Agents 页每一行显示该 Agent 的目标实例和连通状态。从实例列表里删除一个实例前，桌面端先列出指向它的 Agent，要求先改选模型或断开。

### 3.2 能力归属

| 能力 | 归属 | 说明 |
| --- | --- | --- |
| provider、key、路由组、用量、插件、订阅账号 | Daemon | 本地和远端一样 |
| Agent 发现、配置改写、漂移检测 | 桌面端 | 只针对桌面端所在的电脑；每个 Agent 怎么接是一份声明，引擎通用（D37、§3.3） |
| 订阅**新授权**的浏览器一侧 | 桌面端 | 打开浏览器、转交用户粘贴的回调地址或授权码、显示设备码；PKCE 和 token 都在 Daemon（§5.2） |
| 订阅账号**使用**（刷新 token、发请求） | Daemon（经插件） | 接入之后 |
| Agent 本地会话文件 | 桌面端（后续） | 网关侧的会话记录在 Daemon |
| 本地模型（Ollama、LM Studio） | 模型所在机器 | 远端 Daemon 只能访问它自己网络里的模型 |

### 3.3 Agent 用声明扩展（D37）

**问题和 §2.6 的插件界面是同一个**：桌面端是 MyGo 原生 UI，编译后不能动态加载代码，还要签名、公证、打包。如果多支持一个 Agent 就要在桌面端里加代码，用户为了接一个 birdie 还不认识的 Agent 就得自己构建桌面端。Daemon 侧的插件（D21、D22）也不能用：Daemon 不碰任何 Agent（D2），而且那样加一个 Agent 就要重新构建 `birdied`。

**做法：一个 Agent 就是一份声明，桌面端有一个通用引擎。** 声明是纯数据，说明：

| 声明的内容 | 说明 |
| --- | --- |
| 身份 | id、名字、协议（`chat` / `responses` / `anthropic` / `gemini`，决定端点后缀和模型名的写法） |
| 检测 | 可执行文件名、配置目录，用来判断本机装没装 |
| 配置文件 | 路径（可按平台不同）、格式（JSON / JSONC / TOML / YAML / env）、可以覆盖目录的环境变量名 |
| 要写的键 | 键的路径、种类（端点 / 密钥 / 主模型 / 模型列表 / 固定值）、值的模板，以及跟随主模型的次要字段 |
| 生成器 | 算出来的值（模型列表、Codex 的模型目录、单独的 env 文件和启动命令）引用一组固定的具名生成器，生成器实现在桌面端的 Go 代码里。声明不能自带代码；需要新生成器的 Agent 要等一个 birdie 版本 |

引擎负责检测、保格式编辑、stash、applied、漂移和还原，和内置 Agent 走同一条路径（§2.2）。**内置的 Agent 自己也是声明**，这样数据模型由真实 Agent 验证过，别人才照着写得出来。

**声明的来源**：内置（编在桌面端里）、用户目录、社区索引（M3）。

**非内置的声明按“等同代码”对待。** 声明本身是数据，但它指挥桌面端往用户的配置文件里写任意的固定值，而很多配置文件里的值会被当作命令执行（Claude Code 的 `hooks`、Codex 的 `notify`、MCP 服务的 `command`）。所以它的风险和社区插件（§2.5）是同一级的，下面的限制只是缩小范围，不能让一份不可信的声明变得安全：

- **确认**：非内置的声明第一次出现要所有者确认，确认框给出风险说明和一次试写的完整差异（每个文件、每个键、写入的值，密钥打码）。声明内容变了要重新确认；它是数据，重新确认确实能挡住变化，这一点和插件按模块路径确认（D26）不同。确认之前引擎不为它读写任何文件。
- **不冲突**：id 不能和内置的或已加载的相同；它签发的 API Key 名字带前缀，和内置 Agent 的分开（清理旧 key 是按名字做的，§4.3）；两份声明不能写同一个文件的同一个键。
- **路径**：只能以 `~/`、标准配置目录或声明里列出的环境变量开头，不能含 `..`；解析符号链接之后必须仍在用户主目录或标准配置目录下，并且不在禁区里（birdie 自己的数据目录、shell 的启动文件、`~/.ssh`、自启动目录）。加载时检查，每次读写之前再检查。
- **只碰声明里的键**：引擎只读写声明列出的键，不把文件内容交给别处，也不写进日志；密钥不显示。为了断开时还原，被覆盖的键的原值存在桌面端本机的一个只有本人可读的文件里，其中可能有用户自己的密钥；这不算 D20 说的“读取 Agent 的凭证”，那一条指的是不拿它们去用、不交给 Daemon。
- **看不懂就不加载**：格式版本太新或有不认识的内容时整份拒绝，提示更新桌面端。

细节见 [m2/01-plan.md](m2/01-plan.md) §7.2。

## 4. 通信与 API

### 4.1 两个平面

| 平面 | 路径 | 凭证 | 调用方 |
| --- | --- | --- | --- |
| 推理面 | `/v1/*` 等各协议路径 | API Key：每台设备、每个 Agent 一个，可以限定模型，可以吊销 | Agent、任意兼容 OpenAI / Anthropic / Gemini 的客户端 |
| 管理面 | `/api/v1/*` | 管理 header（所有者权限） | 桌面端，或用户自己的脚本 |

**两个平面分开端口（D14）**，各自一个 `http.Server`、各自的路由表：

| | 推理面 | 管理面 |
| --- | --- | --- |
| 参数 | `--listen`，默认 `127.0.0.1:3525` | `--admin-listen`，默认 `127.0.0.1:3526` |
| 本地 | `127.0.0.1:3525` | `127.0.0.1:3526` |
| 远端 | 二进制默认仍是 `127.0.0.1`，Docker 镜像在容器内是 `0.0.0.0`；对外开放由用户决定（§4.4） | 同左 |
| 只接受 | 推理路由和 `/healthz`；`/api/*` 一律 404 | `/api/v1/*` 和 `/healthz`；推理路由一律 404 |
| 凭证 | API Key | 管理 header |

**默认只监听本机（D15）**：两个端口默认都只监听 `127.0.0.1`，本地和远端一样；官方 Docker 镜像是唯一的例外（容器内监听 `0.0.0.0`，§6.2）。开不开放、开放到哪里、用不用 HTTPS，都由部署者自己决定（D13），Daemon 不强制、不检测。Daemon 启动时在日志里打印两个端口的监听地址。

分开端口的好处：防火墙、反向代理、限流可以按端口分别配置；管理面可以完全不暴露到公网，推理面不受影响；两套凭证在路由层面就隔离开，API Key 拿到管理端口也只会得到 404/401。

**健康检查（D36）**：两个端口都提供免认证的 `GET /healthz`，返回 `{"instanceId":"…","plane":"inference"}`（管理端口是 `"admin"`），不含版本等其他信息。用途：桌面端确认推理地址通向的确实是这个实例（§3.1），安装本地服务后等它就绪，以及反向代理和容器的健康检查。

**经反向代理时的流式响应（D16）**：网络虽然交给用户（D13），下面几件事 Daemon 自己要做好，否则常见的反向代理会把流式响应弄坏：

- 流式响应带 `X-Accel-Buffering: no` 和 `Cache-Control: no-cache`，每个事件写完立即 flush，避免 nginx 一类的代理缓冲住整段回复。
- 已经开始向客户端输出后，如果上游超过 15 秒没有新内容，发一次心跳：OpenAI / Gemini 格式发 SSE 注释行（`: ping`），Anthropic 格式发 `event: ping`。避免代理因空闲超时断开（例如 Cloudflare 大约 100 秒）。还没开始输出时不发心跳，因为一旦写出响应头就不能再无感切换到下一个候选。
- 首字节之前没有心跳，所以这一段的总等待要有上限：流式请求从收到到开始输出（排队、换候选、等上游的响应头）最多等 55 秒，超过就中止并返回 `504`。这是实例级设置 `firstByteTimeout`，`0` 表示不限。默认值低于 nginx 默认的 60 秒读超时和 Cloudflare 的约 100 秒，调用方拿到的是网关自己的明确错误，而不是代理的超时页。
- 非流式请求没有办法保活：整段回复生成完之前不会有任何输出，超过代理的空闲超时就会被断开。经反向代理调用耗时长的模型时用流式，或者调大代理的超时。上面的 55 秒上限不用于非流式请求。
- 管理面的 SSE（`/api/v1/events`）同样处理。
- 日志、错误信息、请求记录里一律不出现管理 header 的值和 API Key，只记组名、key 名或前几位。

桌面端只需要记住管理面地址。推理面的对外地址 Daemon 自己无法知道（它在反向代理后面），所以由部署者用 `--public-url`（如 `https://api.example.com`）告诉 Daemon，桌面端从 `GET /api/v1/info` 的 `inferenceURL` 读取。没设置时，监听的是具体地址就返回它；监听的是通配地址（`0.0.0.0`、`[::]`，官方 Docker 镜像就是这样）时没有可用的地址，`inferenceURL` 为空，桌面端要求用户填写推理地址覆盖（D12），并用管理地址的主机名加 `/api/v1/info` 里的推理端口作为预填值。同一个实例从不同网络访问时（局域网、Tailscale、公网），一个 `--public-url` 不够用，所以桌面端可以为每个实例填写本机用的推理地址覆盖（D12），优先于 `inferenceURL`。

### 4.2 管理 API 约定

- REST + JSON。状态推送（路由事件、用量增量、配置变更）用 SSE：`GET /api/v1/events`。
- **契约就是 Go 类型**：两端都是 Go，请求和响应结构放在共享包 `pkg/api`，`pkg/client` 是桌面端用的 Go 客户端。不需要 OpenAPI 生成代码；以后要对外开放 API 时再从类型导出。
- 握手：`GET /api/v1/info` 返回 `version`、`apiVersion`、`capabilities`（启用了哪些插件和能力）、`instanceId`、`hostname`。桌面端按 `apiVersion` 判断兼容性，按 `capabilities` 显示或隐藏功能。
- 兼容策略：`apiVersion` 写成 `主版本.次版本`（如 `1.4`），主版本对应路径 `/api/v1`。
  - **开发期例外**：M1–M3 期间 `apiVersion` 用 `0.x`，不承诺兼容，桌面端和 Daemon 必须同版本使用（`apiVersion` 完全一致）；**M3 发布时定为 `1.0`**，从那时起执行下面的规则。原定 M2 发布时定版，M2 计划评审（2026-12-07）推后：插件、订阅账号、授权这几类接口要到 M3 才有桌面端的界面来用，`pkg/plugin` 也还要改，在那之前冻结等于没验证就承诺只增不改。代价是 M2 的用户在桌面端更新后必须跟着升级本地 Daemon，自定义构建要重建（§6.1）。路径一直是 `/api/v1`。
  - 同一主版本内只增不改。桌面端比 Daemon 旧时，忽略不认识的字段和 capability；桌面端比 Daemon 新时，按 `capabilities` 隐藏 Daemon 还不支持的功能。
  - 要破坏兼容时升主版本：新版 Daemon 在一个主版本周期内同时提供 `/api/v1` 和 `/api/v2`，桌面端支持当前和前一个主版本。这样远端实例早于或晚于桌面端升级都能用。

### 4.3 鉴权（本地和远端是同一套流程）

**管理面：HTTP header 键值（D17）**

- Daemon 配置一组 header 名和值，请求必须带上这个 header 才能访问管理面：

  ```
  X-Birdie-Admin-Key: 3q9v…（随机 32 字节，base64url）
  ```

- **保存（D17）**：Daemon 只保存哈希。`<data-dir>/admin-headers`（0600）每行一组：组 id、组名（通常是设备名）、header 名、值的哈希、创建时间。组 id 是 `add` 时生成的随机值，之后不变，删掉后也不会再分配给别的组；API Key 的归属记的就是它（见下文“推理面”）。明文只在生成时出现一次：`birdied admin-header add/rotate` 的标准输出，或 `POST /api/v1/admin-headers` 的响应。明文不写进文件，也不写进日志（D16）。
- **来源**：`admin-headers` 文件里的各组，加上部署者用 `--admin-header 'Name: value'` 或环境变量 `BIRDIE_ADMIN_HEADER` 传入的一组（明文由部署者自己保管，Daemon 不落盘）。header 名可以自定义，方便配合反向代理的已有约定，默认是 `X-Birdie-Admin-Key`。
- **第一组怎么来**：Daemon 不自动生成，也不在日志里打印任何值。一组都没有时，管理面一律 401，启动日志提示“运行 `birdied admin-header add <设备名>` 生成第一组”。
  - 远端：部署者在服务器上执行 `birdied admin-header add laptop`（容器里是 `docker compose exec birdied birdied admin-header add laptop`），把输出的 header 名和值填进桌面端；或者直接用 `--admin-header` / 环境变量。
  - 本地：桌面端安装并启动服务后，以同一用户身份执行 `birdied admin-header add <本机设备名>`，把输出的明文存进系统钥匙串，用户不用手填。钥匙串里的值丢了，桌面端执行 `rotate` 重新生成（本机同一用户本来就能访问数据目录和控制 socket）。
- **生效**：`birdied admin-header` 经本机控制 socket 请 Daemon 执行，立即生效，不用重启；Daemon 没在运行时报错。Daemon 在一组 header 都没有时也照常启动，所以第一组同样这样生成。Daemon 是数据目录唯一的写入者，不监视文件变化（D34）。
- **校验**：header 名不区分大小写（HTTP 规定），值的哈希做常量时间比较；任意一组匹配即通过。不匹配一律 401，响应里不说明是名错还是值错。
- **多组和撤销（D17）**：新设备的那一组可以用 `birdied admin-header add <name>` 生成，也可以由已接入的桌面端调用 `POST /api/v1/admin-headers` 生成后交给新设备。删掉一组（`remove`）就撤销了对应设备，其他设备不受影响。
- **连带吊销 API Key**：删掉一组只撤销了这台设备对管理面的访问；它签发的 API Key 还写在那台电脑的 Agent 配置里，仍然能调用推理面。设备丢失时这些 key 也应该失效，所以 `remove` 可以带上选项（`birdied admin-header remove <name> --revoke-keys`，或 `DELETE /api/v1/admin-headers/{name}?revokeKeys=true`），把 `owner` 是这一组的 key 全部吊销，结果里列出被吊销的 key。默认不带：设备只是换掉、Agent 还要继续用时，key 应该保留。桌面端（M2）移除设备时列出这台设备签发的 key，并默认勾选“一起吊销”，因为移除设备最常见的原因是丢失。
  - 顺序是先吊销 key、再删这一组。两步各自是一次原子写；中途失败时重新执行同一条命令即可，已经吊销的不会重复处理。
  - 不带选项删掉的组，它签发的 key 照常可用；`GET /api/v1/keys` 标出“签发设备已移除”，可以之后逐个吊销。以后再用同一个组名 `add`，得到的是一个新的组 id，不会接管这些 key（`owner` 记的是组 id，不是组名），按名字清理旧 key 时也清不到它们。所以同一台设备只是丢了管理 header 的值（例如桌面端重装、钥匙串被清掉）时，应该用 `rotate`，不要 `remove` 再 `add`。
- **轮换**：`birdied admin-header rotate <name>` 只换这一组的值，旧值立即失效；组 id 不变，所以这台设备签发的 API Key 归属不变，照常可用，以后也照常能按名字清理。桌面端收到 401 时提示用户更新。
- 管理 header 只用于管理端口；推理端口不认它。

**推理面：API Key（D18）**

- API Key 由管理 API 签发（`POST /api/v1/keys`）、列出、吊销，Daemon 只保存哈希。每个 key 有名字，可以限定能用的模型。
- 按各协议客户端的习惯，从这些位置读取：`Authorization: Bearer`（OpenAI、Claude Code 的 `ANTHROPIC_AUTH_TOKEN`）、`x-api-key`（Anthropic）、`x-goog-api-key` 或 `?key=`（Gemini）。
- 本地实例也要求 API Key，没有 magpie 那种“loopback 免 key”的例外。
- **归属**：每个 key 记录签发它的那组管理 header 的组 id（`owner`），由 Daemon 从认证信息里取。组 id 在实例内唯一且永不复用，所以它就是设备标识；不用桌面端自报的设备名，因为两台电脑的设备名可能相同；也不用组名，因为组被删掉后同名的组可以再建，新的一组不应该接管旧设备的 key。界面和日志里 key 显示为 `<组名>/<name>`，组名按 `owner` 现查；组已经删掉时显示为“已移除的设备”。几台设备共用同一组管理 header 时会被当成同一台设备，所以每台设备应该各用一组（D17）。
- Agent 指向某个实例时，桌面端先签发一个名为 `<Agent>`（dev 构建是 `<Agent>-dev`）的 key，再写进 Agent 配置；断开或切换实例时吊销（§3.1）。
- **清理旧 key 分两步**：`POST /api/v1/keys` 只签发，同一设备下允许暂时有同名的 key；新 key 写进 Agent 配置之后，桌面端调用 `DELETE /api/v1/keys?name=<name>&keep=<新 key 的 id>`，吊销本设备名下同名的其他 key。不在签发时顺手吊销，是因为 Agent 可能正用着那个旧 key，写配置失败时它必须还有效。桌面端重装、状态丢失后再接入同一个 Agent，旧 key 也在这一步清掉，不会留下孤儿 key。

**传输安全不归 Daemon 管（D13）。** 管理 header 和 API Key 在明文 HTTP 上可以被截获，远端部署应由用户用反向代理加 HTTPS（§4.4）。桌面端在管理地址是 `http://` 且不是本机地址时给一句提示，不阻止。

### 4.4 部署示例：Caddy 反向代理到容器

以下只是示例，birdie 不负责这部分，也没有实测。思路：容器不对外映射端口，只有 Caddy 对外，Caddy 自动申请证书并转发到容器。

```yaml
# docker-compose.yml
services:
  birdied:
    image: <birdied 镜像>
    # 镜像已在容器内监听 0.0.0.0（D15）；这里不映射端口，只有同一网络的 Caddy 能访问
    environment:
      BIRDIE_PUBLIC_URL: https://api.example.com
    volumes:
      - ./birdie-data:/data              # admin-headers 文件（只存哈希）也在这里
  caddy:
    image: caddy:2
    ports: ["80:80", "443:443"]
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile
      - caddy_data:/data
volumes:
  caddy_data: {}
```

```
# Caddyfile
api.example.com {
    reverse_proxy birdied:3525
}
admin.example.com {
    reverse_proxy birdied:3526
}
```

- 桌面端添加实例时填 `https://admin.example.com`，以及 `docker compose exec birdied birdied admin-header add laptop` 输出的 header 名和值；Agent 会被写成 `https://api.example.com` 加签发的 API Key。
- 推理流和管理面的 SSE 都是 `text/event-stream`，Caddy 的 `reverse_proxy` 对这类响应会立即转发，不用额外配置。
- 管理面也可以不对公网开放：不写 `admin.example.com` 那段，只在内网或 Tailscale 上访问，或者用 SSH 端口转发。
- 如果给 `admin.example.com` 加了 Basic Auth 或 Cloudflare Access，在桌面端这个实例的“代理认证”里填上（D12）。`api.example.com` 不要加，Agent 带不了这些 header。
- **不要把端口映射到所有地址**：不用 Caddy、改用端口映射时，写成 `-p 127.0.0.1:3526:3526`。`-p 3526:3526` 会绑到宿主机的 `0.0.0.0`，而且 Docker 自己写的 iptables 规则会绕过 ufw 等防火墙，明文的管理面就直接暴露到公网了。
- **访问日志里的 key**：Gemini 客户端可能用查询参数 `?key=` 传 API Key。Caddy 默认不记访问日志；如果开启了，用 filter 去掉这个参数：

  ```
  api.example.com {
      log {
          format filter {
              request>uri query {
                  delete key
              }
          }
      }
      reverse_proxy birdied:3525
  }
  ```

## 5. 订阅账号（D19、D20、D21）

### 5.1 接入方式与插件

订阅上游都由插件提供（§2.4）。账号接入只有一种方式：**新授权**（§5.2），本地实例和远端实例完全一样（D20）。

| 插件 | 阶段 | 说明 |
| --- | --- | --- |
| `birdie-plugin-codex`（ChatGPT / Codex） | M3 | 请求 ChatGPT 的 Codex 后端，自己刷新 token（参照 magpie `gateway/codex_*.go`、`provider/codex_*.go`） |
| `birdie-plugin-claude` | M4 | 订阅桥，见 §5.4 |

### 5.2 新授权（D20）

Daemon 通过插件自己走一遍厂商的登录，得到一份**独立的新会话**，和本机 Agent 的登录没有关系，所以不存在 refresh token 互相顶掉的问题。桌面端只负责“浏览器那一侧”：

```
桌面端 POST /api/v1/accounts/authorize {plugin, method, account?}   # account：重新授权时带上
  → Daemon 调插件 Authorize()，PKCE verifier 留在 Daemon
  → 返回 {authId, url, mode, userCode?, instructions}
  → 桌面端在本机浏览器打开 url，按 mode 走通用流程（§2.6）：
       mode=paste：用户在浏览器里登录，把最后停留页面的地址（或页面显示的授权码）粘贴给桌面端
                  → POST /api/v1/accounts/authorize/{authId}/paste {input}
                  → Daemon 调插件 Finish(authId, input)
       mode=device：桌面端显示 userCode；Daemon 在后台调插件 Finish(authId, "")，
                  插件轮询厂商，结果经 SSE 推给桌面端
  → 插件用授权码换 token，账号变成 ready
```

- token 和 PKCE verifier 只存在于 Daemon，桌面端只经手一次性的授权码。单拿授权码没有 verifier 换不到 token，所以粘贴的内容即使泄露，风险也很低。
- **授权地址只能是 `https://`（D35）**。`url` 是插件给的：Daemon 收到不是 `https://` 的地址直接报错；桌面端自己再检查一遍（远端实例可能是别人构建的），并在打开浏览器前显示域名。否则插件可以让桌面端在用户电脑上打开任意协议的链接，“插件只影响 Daemon”（§2.6）就不成立了。
- **OAuth 授权码类登录一律用 `paste`（D35）**。厂商的回调地址常常固定为 `localhost`（例如 Codex 的 `http://localhost:1455/auth/callback`，OpenAI 只允许这个端口），浏览器跳过去会显示“无法访问此网站”，但地址栏里已经带着 `code` 和 `state`。用户把整个地址粘贴回来即可，插件从中取出授权码并校验 `state`（`pkg/plugin` 提供解析回调地址的辅助函数）。粘贴框也接受纯授权码，适用于厂商页面直接显示授权码的情况。
  - 好处：本地实例、远端实例、Docker、用 curl 调管理面都是同一套流程，浏览器在哪台电脑上都行；桌面端不监听任何端口，不会和正在 `codex login` 的 Codex CLI 抢 1455，也不会被插件指使去监听任意端口。
  - 代价：用户要手动复制一次地址。桌面端的授权界面先说明“浏览器显示无法访问是正常的，复制地址栏的内容粘贴到这里”；授权码几分钟内过期，过期后重新发起。
  - 不支持的情况：厂商页面用脚本把结果直接 POST 到本机端口、地址栏里什么也不留的登录方式。`pkg/plugin` 不提供这种方式。
- **`device` 是可选的补充**：厂商支持设备码时，插件可以额外声明它，用户不用复制地址，在服务器场景下体验更好。厂商可能随时关掉设备码（magpie 就遇到过 ChatGPT 暂停接受 Codex 的设备码），此时插件返回统一错误，桌面端提示改用 `paste`。所以授权码类登录的插件必须提供 `paste`，不能只提供 `device`。
- **重新授权**：账号变成 `needs-reauth` 时，桌面端带上 `account` 再走一遍同样的流程。Daemon 按 `Finish` 返回的 `Subject`（§2.4）识别账号：和 `account` 是同一个就更新它的凭证，设置和用量记录都保留；不是同一个（用户在浏览器里登录了别的账号）就返回 `account_mismatch`，什么都不改。没带 `account` 时，`Subject` 和已有账号相同也是更新，同一个实例里不会出现两个相同的账号。
- 同一个账号在不同实例上各授权一次，是互相独立的会话，不做跨实例判重。

### 5.3 桌面端不读取本机凭证（D20）

订阅账号只能新授权，不提供“把本机 Agent 已登录的账号交给 Daemon”：

- **安全**：插件不能在桌面端放代码（D27），要读本机凭证就只能由插件声明位置、桌面端照着读，恶意插件可以借此让桌面端读出任意文件。
- **token 冲突**：共用同一份 refresh token 时，一方刷新后另一方可能失效；新授权得到的是独立会话，没有这个问题。

因此桌面端不读取任何 Agent 的登录信息或凭证文件，Agent 接入只改写 Agent 的配置（端点、key、模型）。用户本机的 Agent 登录保持原样，和 Daemon 里的账号互不影响。授权完成后，桌面端可以提示“让 Codex 使用这个账号的模型”，走 §3.1 的通用流程。

### 5.4 Claude 订阅桥（M4）

**Claude 订阅桥必须按会话复用 `claude` 进程**，不能每个请求起一个新的 `claude -p`（stream-json）进程，原因：

- **工具调用要求进程一直活着。** Agent 的工具经 MCP 桥接给 `claude`。`claude` 调工具时，Daemon 要把 tool_use 返回给 Agent，等 Agent 下一个 HTTP 请求带回 tool_result，期间 `claude` 进程必须挂着这次调用。一轮对话里的多次请求本来就要落到同一个进程上。
- **不复用就要每次重放整段历史。** 新进程会把整段历史拼成一条消息发出去，提示缓存全部失效；一次编码任务几十轮工具调用，每轮都重写缓存，又慢又费额度。magpie 远端场景还专门用 `--resume` 避免重发历史。

所以 Claude 订阅桥的最低要求是：按会话找回进程、挂起工具调用、超时回收、限制并发进程数、`--resume` 接续。magpie 这部分设计文档有 2,800 多行，代码 9k 行以上，M4 前单独做一次设计评估。这些能力对应 `pkg/plugin` 的可选接口 `SessionAware`，评估确定之后 `pkg/plugin` 才发 v1（D23）。

其他要点（M4 时细化）：

- 参照 magpie，不直接拿 OAuth token 调 Anthropic API，而是在 Daemon 所在机器运行官方 `claude` 程序，token 经 `CLAUDE_CODE_OAUTH_TOKEN` 传入，配置目录放在 Daemon 数据目录里。这是插件自己的上游执行器，不算 Agent 接入，不违反 D2。
- 远端新授权的候选做法：`claude setup-token` 式的授权码流程，得到长期、只有推理权限的 token；代价是拿不到套餐信息和 5 小时 / 周窗口，额度要从回复的限流头里读（参照 magpie `provider/claude_setup_token.go`）。
- 远端主机的出口地区如果不在 Anthropic 支持范围，请求会失败，Daemon 不检测（D13），错误原样显示。

### 5.5 Claude Code 运行时（D28，M4）

首次接入 Claude 账号时，Daemon（`claude` 插件）自动准备 Claude Code，不需要用户另外操作：

1. **检测**：先找机器上已有的 `claude`（PATH 中，版本不低于 birdie 支持的最低版本），再找 Daemon 自己下载过的副本（`<cache>/claude-code/<version>/`）。都没有就下载。
2. **下载**：来源与 Anthropic 官方安装脚本（`claude.ai/install.sh`）相同，按发布清单里的 SHA-256 和文件大小校验，不符合就丢弃。Linux 区分 glibc 和 musl 构建（参照 magpie `internal/libc`）。下载遵循标准的 `HTTPS_PROXY` 等环境变量。副本放在 Daemon 的缓存目录，不进 PATH。不打包进 Docker 镜像，避免再分发 Anthropic 的二进制。
3. **进度**：接入接口立即返回，账号状态是 `preparing`；下载进度通过通用的 SSE `plugin.progress` 事件推给桌面端（§2.6），完成后变成 `ready`。失败时为 `needs-runtime`，桌面端显示原因和“重试”。
4. **保持更新**：只对 Daemon 自己下载的副本生效。每 6 小时检查一次，校验后切换；旧版本延后删除。启动 `claude` 时设置 `DISABLE_AUTOUPDATER=1`。
5. **管理 API**：`GET /api/v1/runtimes/claude-code`，`POST /api/v1/runtimes/claude-code/install`。

### 5.6 安全

| 问题 | 处理 |
| --- | --- |
| 传输 | 授权码只走管理端口，带管理 header；远端加密由用户的反向代理负责（D13），桌面端对非本机的 `http://` 地址给出提示 |
| 存储 | Daemon 端加密存储，原子写；API 响应永远不返回凭证原文。加密密钥也在数据目录（0600），所以这层加密只防备份、同步盘、误传等场景下凭证文件单独泄露；能读整个数据目录的人或者任何插件都能解开，不要把它当成访问控制 |
| 插件交给桌面端的内容 | 授权地址只接受 `https://`，打开前显示域名（§5.2）；图标只当作静态矢量图渲染；说明文字按纯文本显示（§2.6） |
| 厂商条款 | 订阅上游都是社区插件，主仓库和官方产物都不含订阅代码（D29）；插件可以运行时关闭，新模块确认后才启用；构建和启用时要求确认，授权界面有说明（§2.5）。远端实例用数据中心 IP 发请求，更容易触发厂商风控；新授权界面上写明，由用户自行判断 |

## 6. 生命周期

### 6.1 本地 Daemon

- 安装成**用户级服务**：macOS 用 launchd，Linux 用 systemd `--user`，Windows 用任务计划。关掉桌面端，网关继续运行，Agent 不会断。
- **安装**：桌面端先检查默认端口 3525/3526，被占用（例如本机另一个系统用户也装了 birdie）就另选空闲端口，写进服务参数；启动服务，等控制 socket 就绪后执行 `birdied admin-header add <本机设备名>`，把明文存进钥匙串（§4.3、D34）。
- **dev 构建的本地 Daemon（D33）**：桌面端的 dev 构建（`io.github.jorben.birdie.dev`）安装和管理自己的一套本地 Daemon，不碰正式版的：

  | | 正式版 | dev 构建 |
  | --- | --- | --- |
  | 服务名（launchd label、systemd unit、Windows 任务名） | `io.github.jorben.birdie.daemon` | `io.github.jorben.birdie.dev.daemon` |
  | 数据目录 | `~/.config/birdie`（Windows `%APPDATA%\birdie`） | `~/.config/birdie-dev`（Windows `%APPDATA%\birdie-dev`） |
  | 默认端口 | 3525 / 3526 | 3535 / 3536 |
  | 管理 header | 存在正式版的钥匙串条目里 | 存在 dev 构建的钥匙串条目里 |

  服务名由 bundle id 加 `.daemon` 得到；数据目录和端口由桌面端写进服务参数（`--data-dir`、`--listen`、`--admin-listen`），`birdied` 本身没有 dev 模式，仍然是同一个二进制（D3）。dev 端口被占用时同样另选空闲端口。这样 dev 构建的安装、升级、`admin-header rotate` 都不会影响正式版的本地实例。
- **出站代理**：用户级服务拿不到 shell 里的 `HTTPS_PROXY` 等环境变量，从 Finder 启动的桌面端也拿不到。所以本地实例的出站代理由用户在桌面端填写，桌面端把它写进服务定义的环境变量（`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`），再重启 Daemon。Daemon 仍然只读环境变量，不探测系统代理（D13）。个别 provider 要走另一个代理或者不走代理时（国内和海外厂商混用很常见），在 provider 上单独指定，优先于环境变量（M1 计划 §6.1），本地和远端都一样。
- **日志**：`birdied` 默认把日志写到 stderr，由 systemd 或 Docker 收集。但 launchd 要另外指定输出文件，而且不会轮转；Windows 任务计划根本不收集。所以桌面端安装本地服务时带上 `--log-file <data-dir>/logs/birdied.log`，由 Daemon 自己按大小轮转；桌面端的“查看日志”直接读这个文件。
- **启动时探测**：Daemon 每次启动把实际的监听地址写进 `<data-dir>/runtime.json`。桌面端读这个文件得到管理地址，用钥匙串里的管理 header 请求 `/api/v1/info`：
  - 没装：引导安装服务；
  - 版本过旧：`apiVersion` 定为 `1.0` 之前（M3 发布前，§4.2），本地 Daemon 的 `apiVersion` 和桌面端不一致就要求升级。之后，只有本地 Daemon 低于桌面端支持的最低版本（`apiVersion` 主版本不受支持，或缺少必需的 capability）时，才要求升级；其他情况只提示有新版本，用户可以忽略。这样桌面端发版不会每次都逼用户升级，尤其是自定义构建的用户；
  - 升级纯净版：桌面端安装包里带同版本的纯净版 `birdied`，直接替换；
  - 升级自定义构建（`/api/v1/info` 的 `build=custom`）：桌面端不会用纯净版覆盖它，否则插件会消失。本机有 Docker 时用**构建向导**（D31）重建：插件列表预填为当前实例的插件，用户可以增删；向导展示 `birdie-build` 的安全提示，用户确认后代为执行方式 B（相当于带 `--accept-community-plugins=yes`），用 `go version -m` 核对产物里的插件和所选一致，再替换本地 `birdied` 并按下面的规则重启。没有 Docker 时，给出可复制的 `docker build ... --target bin` 命令；本机有 Go 时也给出 `birdie-build` 命令；
  - 安装本地 Daemon 时，也可以直接用向导构建，或者选“使用我自己构建的 birdied”，指定二进制路径。
- **重启**：升级时等没有进行中的请求再重启（参照 magpie 的并发检查 `/v1/magpie/concurrency`），最多等一个上限时间，超时后由用户决定立即重启还是稍后；不做监听 socket 交接（D32）。重启期间约一两秒连不上，Agent 一般会自己重试。
- 只用远端实例的用户可以不装本地 Daemon。

### 6.2 远端 Daemon

- 分发形式：单二进制、Docker 镜像、systemd unit，官方提供的都是纯净版（D29）。要用订阅插件就自己构建二进制或镜像（§2.4）。
- 网络由用户负责（D13）：要不要对外开放、要不要 HTTPS、走什么反向代理，都由部署者决定，示例见 §4.4。
- Docker 镜像用环境变量把容器内的监听地址设为 `0.0.0.0`（容器内的 `127.0.0.1` 无法从容器外访问，D15），暴露范围由 compose 网络或端口映射决定。映射端口时写成 `127.0.0.1:3526:3526` 这种形式，见 §4.4。
- 数据目录放在本地文件系统上。网络共享（SMB、NFS）和部分容器挂载方式上，文件锁和 Unix socket 不一定可靠。官方 Docker 镜像已经把控制 socket 放在容器内（§2.4）；其他部署遇到问题时，用 `--control-socket` 换一个本地路径。
- 自定义构建的远端实例升级时，桌面端给出方式 A 的构建命令（插件列表取自该实例），不代为构建。
- 升级独立于桌面端，靠 §4.2 的兼容策略保证可用。

### 6.3 Agent 直连目标实例（D11）

Agent **直连**目标实例：配置里直接写该实例的推理地址和 API Key（§3.1）。目标实例连不上时 Agent 不可用，用户可以在桌面端把它切到别的实例。

不做“经本地 Daemon 转发”（让 Agent 固定指向本地 Daemon，由本地 Daemon 把各远端实例当作上游 provider）：多个实例之间不整合，Agent 要用哪个实例的模型，就切到哪个实例。

## 7. 仓库布局（建议）

主仓库是一个 Go module（Go 1.27.x，MyGo 的要求），里面嵌一个独立的 `pkg/plugin` module（D23）。

```
birdie/                     # 主仓库：不含任何订阅代码
├── cmd/
│   ├── birdied/            # 干净版 Daemon：只调用 birdied.Main()
│   ├── birdie-build/       # 构建工具（对应 xcaddy），构建时打印安全提示
│   └── birdie-desktop/     # 桌面端入口（MyGo）
├── internal/x/             # Daemon 和桌面端共用的小工具（steady、lastgood、filelock、filememo、lazyre、stall、beat、testenv）
├── internal/daemon/        # 只给 Daemon 用
│   ├── gateway/            # 推理面：IR、协议、路由、回退
│   ├── provider/  group/  account/  usage/  store/
│   ├── api/                # 管理面 handler
│   └── auth/               # 管理 header、API Key
├── internal/desktop/       # 只给桌面端用
│   ├── ui/                 # 对组件库的封装（desktop/ui）
│   ├── pages/              # 各页面
│   ├── instances/          # 实例管理、钥匙串
│   ├── localhost/          # 本地 Agent 管理（只改写 Agent 配置，不读凭证）
│   └── daemonctl/          # 本地 Daemon 的安装、升级
├── pkg/
│   ├── birdied/            # Daemon 的公开入口 Main()，供构建工具生成的 main.go 调用
│   ├── plugin/             # 独立 module（自己的 go.mod，tag 形如 pkg/plugin/v0.3.0）：插件接口、Host、注册表，插件唯一能依赖的部分
│   │   ├── decl/           # 给桌面端的界面声明类型（纯数据，pkg/api 引用）
│   │   └── plugintest/     # 插件一致性测试
│   ├── api/                # 管理 API 的请求和响应类型（契约）
│   ├── client/             # 管理 API 的 Go 客户端
│   └── edit/               # 保格式编辑（移植自 magpie）
├── build/                # Dockerfile 和 VERSION（发布时写入，与 tag 一致）
└── docs/

birdie-plugin-codex/        # 独立仓库，社区插件（M3）
birdie-plugin-claude/       # 独立仓库，社区插件（M4）
```

依赖规则（用测试守住，参考 magpie 的 `TestPluginsImportOnlyCore`）：

- `internal/daemon` 不 import `internal/desktop`（尤其是 Agent 接入代码 `internal/desktop/localhost`）。`claude` 插件运行 `claude` 是它自己的上游执行器，不算 Agent 接入（§5.4）。
- 主仓库不 import 任何插件；插件只依赖 `pkg/plugin` 模块（`birdie-build` 检查依赖图里没有主仓库模块），插件之间不互相 import。
- `pkg/plugin` 模块不依赖主仓库的任何包。
- `internal/desktop` 不 import `internal/daemon`，只能通过 `pkg/client` 访问 Daemon；也不 import `pkg/plugin`，只能用 `pkg/plugin/decl` 里的声明类型。
- `internal/x` 不 import `internal/daemon`、`internal/desktop`，只放与业务无关的小工具。
- `birdied` 的二进制里不包含 MyGo 和组件库（用 `go list -deps` 检查）。

## 8. 分期

| 阶段 | 内容 | 完成标准 |
| --- | --- | --- |
| M1 Daemon | `birdied`：推理面核心、**只支持 API Key 类 provider**、路由组、用量、管理 API v1（独立端口）、管理 header（多组）和 API Key 认证、运维子命令；`pkg/plugin` v0 独立模块（接口、Host、注册表）、`pkg/birdied.Main()`、`birdie-build` 构建工具；用一个私有的 Codex 插件原型校验 `pkg/plugin` 接口（不发布）；并行做一个桌面端技术验证原型（MyGo + Onevra，三个平台，见 [desktop-ui.md](desktop-ui.md) §6） | 手动配置 Agent 后能用；用 curl 加管理 header 能完成所有管理操作；`birdie-build` 能编进 Codex 插件原型，并完成新授权和一次对话；桌面端技术验证有明确结论 |
| M2 桌面端 + 本地 | MyGo + Onevra 壳、`desktop/ui` 封装、主要页面、本地 Daemon 的安装和升级（端口冲突、`runtime.json`、管理 header 存钥匙串）、Agent 声明引擎（D37，§3.3）和本地 Agent 管理（4 个 Agent，尽量写成内置声明）；Windows 和 Linux 实机检查。计划见 [m2/01-plan.md](m2/01-plan.md) | 新用户只用桌面端就能完成安装、添加 provider、接入 Agent；一份放进用户目录的第三方 Agent 声明，确认后能接入 |
| M3 多实例 + Codex | 多个远端实例的管理、Agent 在实例间切换（先选实例再选模型，API Key 签发与吊销）、Docker 镜像和 Caddy 部署示例文档；`birdie-plugin-codex` 独立仓库：新授权（本地和远端，含粘贴回调地址和可选的设备码两种通用流程，D35）；`plugintest` 一致性测试；插件的确认、启用和各处安全提示（§2.5）；桌面端识别自定义构建、本地实例的构建向导（D31）；实例的代理认证和推理地址覆盖（D12）；`build/Dockerfile`（镜像和任意平台二进制两种产出）；管理 API 评审后 `apiVersion` 定为 `1.0`（§4.2）；Agent 声明的社区索引（§3.3） | 一个桌面端同时管理本地和两个以上远端实例；不同 Agent 分别使用不同实例的模型；Codex 账号在本地和远端都完成新授权并正常对话；官方产物 `go version -m` 中没有任何插件模块；自定义构建的插件在所有者确认前不提供服务，三种确认方式都可用；有 Docker 的机器上能用构建向导升级带插件的本地实例 |
| M4 Claude 与扩展 | `birdie-plugin-claude`（订阅桥，先做设计评估，确定 `SessionAware`）、`pkg/plugin` 发 v1、Claude Code 运行时；本地会话解析等按需推进 | Claude 账号在本地和远端都能接入并完成带工具调用的多轮任务 |

## 9. 待决策事项

已决：D1–D37（见 §0）。

仍待决策：

1. Daemon 和桌面端是否分开发版、各自有版本号。目前本地 Daemon 只有低于桌面端支持的最低版本时才要求升级（§6.1），能缓解桌面端发版逼着用户重建自定义 `birdied` 的问题；分开发版能彻底解决，代价是要维护兼容矩阵。建议 M3 前根据实际发版频率再定。
