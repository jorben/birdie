# birdie 架构：桌面端 + Daemon

> 状态：草案 v11（2026-12-04）。标了「待决策」的地方需要确认。
> 背景：magpie 的结构分析见 [magpie/](magpie/README.md)；桌面端 UI 选型见 [desktop-ui.md](desktop-ui.md)。magpie 各模块的迁移清单见 [magpie/10-migration-notes.md](magpie/10-migration-notes.md)（已按本文 v11 重新评审）。

## 0. 已确定的决策

| # | 决策 |
| --- | --- |
| D1 | 架构是**桌面端 + Daemon**。桌面端可以连本地 Daemon，也可以连远端实例 |
| D2 | **Daemon 只负责网关核心**；**本地 Agent 的管理归桌面端**，Daemon 不碰任何 Agent |
| D3 | 本地 Daemon 和远端实例是**同一套代码、同一个二进制**，差别只在配置 |
| D4 | Daemon **不提供 Web UI**，唯一的界面是桌面端 |
| D5 | 实例是**单用户多设备**：一个所有者，每台设备一组自己的管理 header（§4.3） |
| D6 | ~~桌面端发现的订阅账号支持导入远端实例~~（v6 改为 D19） |
| D7 | 桌面壳用 **MyGo**，界面用它的原生 UI（纯 Go，GPU 绘制，无 WebView）。组件库定为 **Onevra**（见 [desktop-ui.md](desktop-ui.md)） |
| D8 | **不做独立的客户端 CLI**，理由见 §2.3 |
| D9 | ~~本地实例导入本机订阅账号时只做“移交”~~（v11 被 D31 取代） |
| D10 | 支持的订阅：**Codex / ChatGPT**（M3）和 **Claude**（订阅桥推迟到 M4，§5.4） |
| D11 | 管理 API 和推理 API **分开端口**，本地和远端都一样（§4.1） |
| D12 | 桌面端同时管理**本地实例和多个远端实例**（§2.2） |
| D13 | **每个 Agent 可以选择任意实例中的模型**（§3.1） |
| D14 | 两个端口**默认只监听 `127.0.0.1`**，本地和远端相同；对外暴露由部署者显式配置（§4.1） |
| D15 | 首次接入 Claude 账号时，Daemon **自动检测并下载** Claude Code（M4，§5.5） |
| D16 | 管理端口用 **HTTP header 键值**认证：header 名和值都由 Daemon 配置，**支持多组**（每台设备一组，可单独撤销），本地和远端同一套（§4.3） |
| D17 | 推理端口用 **API Key** 认证（网关 key，由管理 API 签发和吊销，§4.3） |
| D18 | **Daemon 不处理网络问题**：只提供明文 HTTP，不做 TLS、证书固定、隧道、出口地区检测。HTTPS、对外暴露、防火墙由用户自己解决，例如用 Caddy 反向代理到容器（§4.4） |
| D19 | **远端实例只做独立的新授权**（v11 起本地实例也一样，见 D31）：Daemon 自己走一遍厂商的登录流程，得到一份和本机 Agent 无关的新会话（§5.2） |
| D20 | **订阅上游以插件形式提供**，可单独开关（§2.4） |
| D21 | ~~本地实例默认新授权，导入保留为快捷选项~~（v11 被 D31 取代） |
| D22 | 插件采用 **Caddy 式构建**：插件放在各自的仓库（独立 Go module），不在主仓库；构建时用构建工具编进 `birdied` 进程。不移植 pluginrt，不做独立进程插件（§2.4） |
| D23 | 多实例简化：旧实例上的 API Key 吊销失败只提示，不排队重试；离线实例的模型不显示，不缓存（§3.1） |
| D24 | Daemon 对流式响应关闭反向代理缓冲、长时间无输出时发心跳；日志不记录管理 header 和 API Key（§4.1） |
| D25 | 本地 Daemon 升级不做监听 socket 交接，等没有进行中的请求再重启（§6.1） |
| D26 | 单个 Agent 混用多个实例的模型放到 M4，依赖“经本地 Daemon 转发”（§6.3） |
| D27 | **官方只发布纯净版**：官方的 `birdied` 二进制、桌面端安装包里带的 `birdied`、Docker 镜像都不含任何插件。要用订阅的用户自己用 `birdie-build` 构建（§2.4、§2.5） |
| D28 | **所有插件都按社区插件对待**，包括 birdie 团队自己写的；不分官方和非官方，不做“已认证”标记。**每个插件都标注安全提示**（§2.5） |
| D29 | **构建放进 Dockerfile**：主仓库提供 `build/Dockerfile`，构建所需的 Go 工具链和 `birdie-build` 都在构建镜像里。用户只要有 Docker，就能构建自定义镜像，或者产出任意平台的 `birdied` 二进制（§2.4） |
| D30 | **插件不需要改桌面端代码**：插件的界面需求全部以数据声明（授权方式、设置项、额度、状态进度），桌面端用通用组件渲染。官方桌面端适用于任何插件组合，用户只需自己构建 Daemon（§2.6） |
| D31 | **订阅账号只做新授权，本地和远端都一样，不做“导入本机账号”**。桌面端不读取任何 Agent 的登录信息或凭证文件（§5.3） |

## 1. 与 magpie 的区别

| | magpie | birdie |
| --- | --- | --- |
| 网关跑在哪 | GUI 进程可以自己起网关；也可以 `serve` 或 `daemon` 无头运行 | 只在 Daemon 里，桌面端进程从不起网关 |
| UI 和后端 | 同进程；WebView 加载原生 JS，通过 `/api/*` 通信 | 不同进程；MyGo 原生 UI，通过带版本号的管理 API 通信 |
| Web UI | `magpie web`、App 的浏览器访问 | 没有 |
| 管理远端 | 在窗口里打开远端自己的网页，一次一个 | 同一个桌面端同时管理本地和多个远端实例 |
| 使用远端的模型 | 用 `remote-magpie` provider，本地 magpie 再转发一次 | 每个 Agent 直接指向它所选模型所在的实例 |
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
│  │ 127.0.0.1:3425/26 │◀──────────────┼────────────────┘(指向本地时)│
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

图中每个 Daemon 都有两个端口：推理面（默认 3425，Agent 连，API Key 认证）和管理面（默认 3426，桌面端连，管理 header 认证），见 §4.1。Daemon 自己只说明文 HTTP，远端的 HTTPS 和对外暴露由用户的反向代理负责（D18）。

### 2.1 Daemon：`birdied`（网关核心）

| 模块 | 内容（对应 magpie） |
| --- | --- |
| 推理面 | `/v1/chat/completions`、`/v1/responses`、`/v1/messages`、Gemini、`/v1/models`；IR 和协议转换、候选、回退、冷却、亲和、并发（`internal/gateway` 的核心子集） |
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
| 推理面监听 `--listen` | `127.0.0.1:3425`（默认） | 默认同样是 `127.0.0.1:3425`；怎么对外开放由用户决定（反向代理、改监听地址） |
| 管理面监听 `--admin-listen` | `127.0.0.1:3426`（默认） | 同上 |
| 管理 header | 首次启动自动生成，写入 `<data-dir>/admin-header`（0600），桌面端直接读取 | 首次启动自动生成，或用 `--admin-header` / 环境变量指定；用户把 header 名和值填进桌面端 |
| HTTPS | 不需要（只有 loopback） | Daemon 不管，由用户的反向代理负责（D18） |
| 数据目录 | `~/.config/birdie` | `--data-dir`，容器里是 `/data` |
| 进程管理 | 桌面端安装成用户级服务 | systemd / Docker |

两种情况走的是同一套鉴权流程（§4.3），代码里没有“本地模式”的分支。

### 2.2 桌面端：`birdie Desktop`

- **原生 UI**：所有页面都用 MyGo `ui` 加 Onevra 组件写成，数据来自当前选中实例的管理 API。页面只调用 birdie 自己的 `desktop/ui` 封装层，不直接调用组件库。
- **实例管理（D12）**：维护实例列表，一个本地实例加任意多个远端实例，每个实例有名字、管理地址（用户填写，可以是 `https://` 反向代理地址）、管理 header 的名和值（值存在系统钥匙串，MyGo 提供 secrets API）。桌面端同时和所有实例保持连接（各自一条 SSE），实例列表显示在线状态、版本和兼容性；UI 用“当前实例”切换器决定页面显示哪个实例的数据。
- **跨实例模型选择器**：汇总所有在线实例的模型列表，供 Agent 选模型（§3.1）。
- **本地 Agent 管理（LocalHost）**：在桌面端进程里直接调用 Go 代码，不经过 Daemon：
  - 发现本机装了哪些 Agent，显示版本；
  - Agent/Field 抽象，Connect / Pick / Drift / Disconnect，用 stash 和 applied 记录改动、断开时还原（移植自 magpie `internal/agent`，首批只接 Claude Code、Codex、Gemini CLI、OpenCode）；
  - 保格式编辑（移植自 magpie `internal/edit`）；
  - 为任一实例发起订阅的新授权（默认方式）：打开本机浏览器，把授权码转给 Daemon（§5.2）；
  - 桌面端不含任何插件专属代码，插件相关的界面都由插件声明的数据生成（§2.6）。
- **桌面集成**：托盘、单实例、通知、自动更新、打包签名，都用 MyGo 自带的能力。
- **本地 Daemon 的管理**：安装、启动、升级本地 `birdied`（§6.1）。

### 2.3 不做独立的客户端 CLI（D8）

CLI 不是核心，可以去掉：

- 管理操作都可以在桌面端完成；需要脚本化时，直接用 HTTP 调管理 API（带上管理 header 即可）。
- 本地 Agent 管理归桌面端（D2），不需要命令行版本。
- 去掉后，客户端少一个要维护的入口，也不用再给 magpie 约 60 个子命令找对应。

`birdied` 二进制自己保留几个**运维子命令**。这些是 Daemon 的启动参数，不是客户端：

| 子命令 | 作用 |
| --- | --- |
| `birdied serve` | 启动（默认） |
| `birdied admin-header list\|add <name>\|remove <name>\|rotate <name>` | 管理各组管理 header（设备丢失时 remove 那一组，其他设备不受影响） |
| `birdied version` | 版本和 API 版本 |

代价：没有桌面的服务器上的 Agent，birdie 不会自动接入，需要用户手动把网关地址和 key 写进 Agent 配置。日后有需求时，可以把 LocalHost 包装成一个小 CLI，代码可以直接复用。

### 2.4 插件（D20、D22）：不用 pluginrt，用 Caddy 式构建

**插件支持不依赖 pluginrt。** magpie 有两套东西都叫“插件”，容易混：

| | 是什么 | birdie 是否需要 |
| --- | --- | --- |
| magpie `pluginrt` | 内置功能模块的**运行时开关**：Requires/Provides 依赖图、InUse（在用就关不掉）、Reconcile、设置 schema、窗口槽位。主要服务于“窗口里隐藏页面” | 不需要。birdie 的 UI 是独立的桌面端，Daemon 没有页面要挂；依赖图和 InUse 是为“功能很多、还要能关”准备的 |
| magpie 订阅插件 | 社区的 OpenCode 插件（npm 包），跑在 Bun 子进程里，负责登录、刷新、列模型、发请求、查额度 | 需要“订阅上游可插拔”这个能力，但不必用 Bun 和 OpenCode 生态 |

birdie 订阅插件的做法（D22，参照 Caddy 的模块和 xcaddy）：

**1. 插件接口在主仓库的公开包 `pkg/plugin` 里**，覆盖订阅上游要做的所有事：

```go
type Plugin interface {
    Info() Info                                          // id、名称、版本、协议，以及给桌面端的界面声明（§2.6）
    Authorize(ctx context.Context, method string) (AuthStart, error) // 开始新授权（§5.2）
    Finish(ctx context.Context, authID, code string) (Credential, error)
    Refresh(ctx context.Context, c Credential) (Credential, error)
    Models(ctx context.Context, c Credential) ([]Model, error)
    Do(ctx context.Context, c Credential, req *Request) (*http.Response, error)
    Quota(ctx context.Context, c Credential) (Quota, error)
}

func Register(p Plugin) // 插件在 init() 里调用
```

插件只能用主仓库 `pkg/` 下的包。Go 不允许别的 module import `internal/`，所以“插件只能碰公开接口”这条边界由编译器保证，不用再写测试守。

**2. 每个插件是一个独立仓库、独立的 Go module**，例如 `github.com/<org>/birdie-plugin-codex`，`go.mod` 依赖主仓库的某个版本，在 `init()` 里 `plugin.Register(...)`。主仓库里没有任何订阅代码。

**3. 构建工具 `birdie-build`（对应 xcaddy）把插件编进 `birdied`**：

```sh
birdie-build \
  --birdie v0.4.0 \
  --with github.com/<org>/birdie-plugin-codex@v0.3.1 \
  --with github.com/<org>/birdie-plugin-claude=../birdie-plugin-claude   # 本地开发用 replace
```

它在临时目录生成一个 `go.mod` 和下面这个 `main.go`，然后 `go build`：

```go
package main

import (
    "github.com/<org>/birdie/pkg/birdied"
    _ "github.com/<org>/birdie-plugin-codex"
    _ "github.com/<org>/birdie-plugin-claude"
)

func main() { birdied.Main() }
```

所以主仓库要把 Daemon 的入口暴露成公开函数 `pkg/birdied.Main()`；主仓库自己的 `cmd/birdied` 也只是调用它，编出来的是不带任何插件的干净版本。`birdie-build` 放在主仓库的 `cmd/birdie-build`，几百行，本质是“生成 main.go + `go mod tidy` + `go build`”，也可以直接手写这两个文件来构建。

**4. 发布（D27）**：官方产物一律是纯净版，就是主仓库 `cmd/birdied` 直接编出来的二进制，不经过 `birdie-build`，不含任何插件：

| 官方产物 | 内容 |
| --- | --- |
| `birdied` 二进制（各平台） | 纯净版 |
| 桌面端安装包 | 桌面端 + 纯净版 `birdied` |
| Docker 镜像 | 纯净版 |

要用订阅的用户自己构建，得到自定义的 `birdied`。纯净版可以直接用 `go version -m birdied` 核对：依赖里没有任何插件模块。

**构建方式（D29）**：推荐用 Docker，本机不需要装 Go。

| 方式 | 需要 | 产出 |
| --- | --- | --- |
| A. Docker → 镜像 | Docker | 自定义 `birdied` 镜像，用于远端部署 |
| B. Docker → 本机二进制 | Docker（BuildKit） | 任意平台的 `birdied` 二进制（macOS / Windows / Linux），用于本地实例或不用容器的服务器 |
| C. 本机 Go | Go 1.27.x | 直接运行 `birdie-build` |

主仓库提供 `build/Dockerfile`，三个阶段：`build` 阶段基于固定版本的 Go 镜像，安装指定版本的 `birdie-build` 并编译；`bin` 阶段是 `scratch`，只放二进制，给方式 B 导出；最后的默认阶段是运行镜像，给方式 A。

```dockerfile
# build/Dockerfile（示意）
ARG GO_IMAGE=golang:1.27.3-bookworm       # 发布时固定到 digest
FROM ${GO_IMAGE} AS build
ARG BIRDIE_VERSION                        # 必填，例如 v0.4.0
ARG PLUGINS=""                            # 空格分隔：module@version
ARG ACCEPT_COMMUNITY_PLUGINS=""           # PLUGINS 非空时必须为 yes
ARG GOOS=linux
ARG GOARCH=amd64
RUN go install github.com/<org>/birdie/cmd/birdie-build@${BIRDIE_VERSION}
RUN CGO_ENABLED=0 GOOS=${GOOS} GOARCH=${GOARCH} birdie-build \
      --birdie ${BIRDIE_VERSION} --plugins "${PLUGINS}" \
      --accept-community-plugins="${ACCEPT_COMMUNITY_PLUGINS}" \
      --out /out/birdied

FROM scratch AS bin
COPY --from=build /out/ /

FROM debian:bookworm-slim                 # 带 libc 和 ca-certificates，claude 插件要运行外部程序
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/birdied /usr/local/bin/birdied
VOLUME /data
ENTRYPOINT ["birdied", "serve", "--data-dir", "/data"]
```

```sh
# A. 构建镜像（构建上下文直接用主仓库的 git 地址，不用 clone）
docker build -t my/birdied:0.4.0 \
  --build-arg BIRDIE_VERSION=v0.4.0 \
  --build-arg PLUGINS="github.com/someone/birdie-plugin-codex@v0.3.1" \
  --build-arg ACCEPT_COMMUNITY_PLUGINS=yes \
  "https://github.com/<org>/birdie.git#v0.4.0:build"

# B. 产出 Apple 芯片 Mac 上用的二进制，写到 ./out/birdied
docker build --target bin --output type=local,dest=./out \
  --build-arg GOOS=darwin --build-arg GOARCH=arm64 \
  --build-arg BIRDIE_VERSION=v0.4.0 --build-arg PLUGINS="..." \
  --build-arg ACCEPT_COMMUNITY_PLUGINS=yes \
  "https://github.com/<org>/birdie.git#v0.4.0:build"
```

要点：

- **安全提示在 Docker 里同样生效**：构建不能交互确认，所以 `PLUGINS` 非空而 `ACCEPT_COMMUNITY_PLUGINS` 不是 `yes` 时，`birdie-build` 打印风险说明和插件列表后直接失败。提示也会出现在构建日志里。`PLUGINS` 为空时构建出纯净版。
- **跨平台靠 Go 交叉编译**，所以 Daemon 核心和每个插件都必须是纯 Go（`CGO_ENABLED=0`）。这条加进插件约束，`plugintest` 里检查。
- **方式 B 产出的 macOS / Windows 二进制没有签名**。在本机生成的文件不带“来自网络”的标记，本地运行一般不受 Gatekeeper / SmartScreen 拦截；但拷到别的机器上可能会被拦。
- **网络和私有仓库**：构建时要从 Go 模块代理下载插件，可以用 `--build-arg GOPROXY=...` 换代理；私有插件仓库用 BuildKit 的 `--secret` 传 git 凭证，不写进镜像。
- **可复现**：`GO_IMAGE` 和 `BIRDIE_VERSION` 固定、插件写明版本时，同样的参数构建出同样的依赖；插件的模块和校验和仍然嵌在二进制里（`go version -m`）。

**5. 运行时开关**：Daemon 配置里一个启用列表，管理 API `GET/PUT /api/v1/plugins`。关掉后，它的账号保留，但模型不再列出，请求返回 404。`GET /api/v1/info` 返回 `build`（`official` 表示纯净版，`custom` 表示 `birdie-build` 构建）和 `plugins`：每个编进来的插件的模块路径、版本和校验和。这些信息由 Daemon 用 `runtime/debug.ReadBuildInfo()` 从自身二进制里读出，不是插件自己报的，所以插件没法伪装成别的模块。桌面端只显示实际存在的插件。

**要守住的约束：**

| 约束 | 做法 |
| --- | --- |
| 插件和主仓库的版本兼容 | `pkg/plugin` 按语义化版本管理：同一主版本内只加不改；要破坏兼容就升 module 主版本（`/v2`）。Go 的最小版本选择会取所有插件要求的最高主仓库版本，插件要求的版本比 `--birdie` 指定的新时，构建工具报错说明 |
| 可复现构建 | `birdie-build` 把生成的 `go.mod`/`go.sum` 留在输出目录；模块版本和校验和也嵌在二进制里，`go version -m` 可查 |
| 插件行为一致 | 主仓库提供 `pkg/plugin/plugintest`：一组所有插件都要通过的测试（授权、刷新、列模型、流式请求、错误映射），用假的厂商服务器跑，参照 magpie 的 parity 测试 |
| 纯 Go | Daemon 核心和插件都不用 cgo（`CGO_ENABLED=0`），才能在 Docker 里交叉编译到所有平台（D29） |
| 插件出错不拖垮 Daemon | 调用插件的地方统一 `recover`，panic 记日志并把该账号标成错误，其他请求照常 |
| 其他扩展点 | 路由策略、Masker、观察者暂时只在主仓库内部用 Go 接口实现；有外部需求时再按同样方式挪到 `pkg/` |

**与其他做法的比较：**

| 做法 | 插件代码位置 | 运行方式 | 结论 |
| --- | --- | --- | --- |
| magpie `pluginrt` | 主仓库 | 进程内，运行时开关 | 不需要，见上表 |
| 主仓库 `plugins/` + build tag | 主仓库 | 进程内 | 简单，但订阅代码留在主仓库 |
| **Caddy 式（采用）** | **独立仓库** | **进程内** | 主仓库和官方产物都干净，性能和调试与内置无异；代价是要维护构建工具，用订阅的用户要自己构建 |
| 独立进程（JSON over stdio） | 独立仓库 | 子进程 | 可以热插拔，但要设计协议、管进程、处理流式转发，不做 |
| Go 标准库 `plugin` 包 | 独立仓库 | 动态加载 | 不支持 Windows，要求工具链和依赖版本完全一致，不考虑 |

### 2.5 社区插件与安全提示（D28）

所有插件都是社区插件，birdie 团队自己写的（比如 `birdie-plugin-codex`）也一样：放在独立仓库，按同样的方式构建、同样的提示，没有“官方插件”“已认证”这类区别。主仓库不维护插件列表，也不审核插件。

**为什么每个插件都要提示**：插件编进 `birdied` 进程，和 Daemon 有完全相同的权限。`pkg/plugin` 只限制了插件“该调用什么”，限制不了它“能做什么”。一个插件可以：

- 读到所有经过 Daemon 的请求和回复内容；
- 读到 Daemon 保存的所有凭证（provider key、订阅 token），以及数据目录里的任何文件；
- 任意联网、启动进程；
- 以用户的订阅账号调用厂商接口，这可能违反厂商条款，导致账号被封。

**提示出现在这些地方：**

| 位置 | 内容 |
| --- | --- |
| `birdie-build` 构建时 | 列出每个要编进来的模块路径和版本，打印上面这段风险说明；不加确认参数（`--yes`）时要求在终端确认 |
| `birdied` 启动日志 | `build=custom`，逐个列出插件的模块路径、版本、校验和 |
| 桌面端实例列表 | 自定义构建的实例显示“含社区插件 N 个”标记 |
| 桌面端插件页 | 每个插件常驻“社区插件”标记和风险说明，显示模块路径、版本、校验和、仓库链接（从模块路径推出） |
| 启用插件时 | 确认框：风险说明 + 模块路径和版本，用户确认后才启用 |
| 新授权时 | 确认框再说一次：凭证将交给该插件处理；远端实例另外提示数据中心 IP 更容易触发厂商风控 |

**新编进来的插件默认不启用。** Daemon 记录每个插件“被确认时”的模块路径和版本：

- 第一次出现的插件，状态是 `unconfirmed`，不加载账号、不列模型；
- 所有者在桌面端看过提示、确认后（`PUT /api/v1/plugins/{id}`，请求里带上要确认的模块路径和版本），才变成启用；
- 之后插件的模块路径或版本变了（重新构建换了版本），回到 `unconfirmed`，桌面端显示“版本已变：v0.3.1 → v0.4.0”，确认后才继续用。账号保留，只是暂停服务。

这样，即使有人替用户构建了一个带插件的 `birdied`，插件也要等所有者本人在桌面端确认后才会接触到账号。不过插件代码在进程启动时就加载了（`init()` 已经执行），“不启用”只能挡住正常的调用路径，挡不住恶意代码，这一点也写进提示里：**只构建你信任的插件**。

### 2.6 插件与桌面端：声明式界面（D30）

**问题**：如果某个插件需要桌面端里有专门的代码（比如一个专属设置页，或者知道去哪里读本机 Agent 的登录），那用户就得连桌面端一起自己构建。而桌面端是 MyGo 原生 UI，编译后没法动态加载界面代码，构建和签名都比 Daemon 麻烦得多。

**做法：桌面端完全不认识具体插件，插件需要的界面都用数据描述**，经 `GET /api/v1/plugins` 交给桌面端，由通用组件渲染。v9 之前的设计里有两处插件专属逻辑放在桌面端：授权回调端口改成了插件声明；本机凭证位置随“导入”一起删除（D31）。

| 插件的界面需求 | 插件声明什么 | 桌面端怎么处理 |
| --- | --- | --- |
| 基本信息 | 名称、描述、图标（SVG，限制大小）、仓库地址 | 插件页和 provider 列表里显示 |
| 新授权 | 授权方式列表，每种是固定几类之一：`device`（设备码）、`code`（用户粘贴授权码）、`loopback`（浏览器跳回本机某端口，端口和路径由 `AuthStart` 给出）；加一段说明文字 | 三类各有一套通用流程（§5.2）。插件声明了桌面端不认识的类型时，提示“需要更新桌面端” |
| 账号设置 | 设置项的 schema：字段名、类型（字符串 / 数字 / 布尔 / 枚举 / 密文）、默认值、说明、校验范围 | 用 Onevra 的 Settings / 表单组件自动生成；值保存在 Daemon，密文字段只写不回显 |
| 额度 | 统一的 `Quota` 结构：若干窗口，每个窗口有名称、已用比例或数量、重置时间 | 通用的额度卡片和图表 |
| 后台任务进度 | 账号状态 + 通用进度事件（标题、百分比、说明文字），经 SSE `plugin.progress` 推送 | 通用进度条；例如 Claude 插件下载 Claude Code（§5.5） |
| 错误 | 统一错误码（需要重新授权、额度用完、厂商拒绝……）+ 原文 | 通用提示，带“重新授权”等按钮 |

**明确不支持**：插件自带界面页面、自定义组件、在桌面端执行代码。所有插件只能用上表这几种声明。需要新的界面能力时，在主仓库加一种新的声明类型，桌面端和 Daemon 一起升级，并通过 `apiVersion` 和 `capabilities` 协商。

**守住边界**：桌面端（`internal/desktop`）只依赖 `pkg/api` 里的声明类型，不 import `pkg/plugin`，更不 import 任何插件，这条用依赖测试守住。

**结论**：按这套设计，插件只影响 Daemon；桌面端既不含插件专属代码，也不读取任何凭证文件。用户只需自己构建 `birdied`（§2.4 的方式 A/B/C），官方桌面端适用于任何插件组合。

## 3. 两个关键区分

### 3.1 Agent 选择任意实例中的模型（D13）

**每个 Agent 都有自己的目标实例**，由它选的模型决定：

- 模型选择器汇总所有已添加实例的模型（各实例的 `GET /api/v1/models`），按实例分组显示，例如 `家里 NAS › deepseek/deepseek-v4-pro`、`本机 › group/daily`。离线实例的模型不显示，也不缓存（D23）；实例在列表里标为离线。
- 选中某个实例的模型时，如果它不是这个 Agent 当前的目标实例，桌面端按顺序：
  1. 确认该实例的推理地址（`/api/v1/info` 的 `inferenceURL`）从本机能连通，连不通就拒绝并说明原因（例如远端推理端口还在默认的 `127.0.0.1`，或反向代理没配好）。桌面端只做检测，不替用户解决网络问题（D18）；
  2. 在新实例上为“本机设备 / 这个 Agent”签发 API Key；
  3. 改写 Agent 的 base URL、key 和模型（stash / applied 照常记录）；
  4. 吊销旧实例上的那个 key。吊销失败（例如旧实例离线）只在界面上提示，列出那个 key 的名字，由用户之后到该实例的 key 列表里手动删除，不排队重试（D23）。
- 不同的 Agent 可以用不同的实例：比如 Claude Code 走远端 NAS，Codex 走本机。

**限制：同一个 Agent 的所有模型字段必须来自同一个实例。** 一个 Agent 只有一个 base URL（如 Claude Code 的 `ANTHROPIC_BASE_URL`），所以 Claude Code 的 opus / sonnet / haiku 档位、子 Agent 模型这类次要字段，只能从当前目标实例里选。主模型换到另一个实例时，指向旧实例的次要字段重置为“跟随主模型”，并提示用户。单个 Agent 混用多个实例需要“经本地 Daemon 转发”（§6.3，M4）。

**“正在查看的实例”和 Agent 的目标实例互不影响。** UI 切到哪个实例看用量、改路由组，都不会改变任何 Agent；Agents 页每一行显示该 Agent 的目标实例和连通状态。从实例列表里删除一个实例前，桌面端先列出指向它的 Agent，要求先改选模型或断开。

### 3.2 能力归属

| 能力 | 归属 | 说明 |
| --- | --- | --- |
| provider、key、路由组、用量、插件、订阅账号 | Daemon | 本地和远端一样 |
| Agent 发现、配置改写、漂移检测 | 桌面端 | 只针对桌面端所在的电脑 |
| 订阅**新授权**的浏览器一侧 | 桌面端 | 打开浏览器、转交授权码；PKCE 和 token 都在 Daemon（§5.2） |
| 订阅账号**使用**（刷新 token、发请求） | Daemon（经插件） | 接入之后 |
| Agent 本地会话文件 | 桌面端（后续） | 网关侧的会话记录在 Daemon |
| 本地模型（Ollama、LM Studio） | 模型所在机器 | 远端 Daemon 只能访问它自己网络里的模型 |

## 4. 通信与 API

### 4.1 两个平面

| 平面 | 路径 | 凭证 | 调用方 |
| --- | --- | --- | --- |
| 推理面 | `/v1/*` 等各协议路径 | API Key：每台设备、每个 Agent 一个，可以限定模型，可以吊销 | Agent、任意兼容 OpenAI / Anthropic / Gemini 的客户端 |
| 管理面 | `/api/v1/*` | 管理 header（所有者权限） | 桌面端，或用户自己的脚本 |

**两个平面分开端口（D11）**，各自一个 `http.Server`、各自的路由表：

| | 推理面 | 管理面 |
| --- | --- | --- |
| 参数 | `--listen`，默认 `127.0.0.1:3425` | `--admin-listen`，默认 `127.0.0.1:3426` |
| 本地 | `127.0.0.1:3425` | `127.0.0.1:3426` |
| 远端 | 默认仍是 `127.0.0.1`；对外开放由用户决定（§4.4） | 同左 |
| 只接受 | 推理路由；`/api/*` 一律 404 | `/api/v1/*`；推理路由一律 404 |
| 凭证 | API Key | 管理 header |

**默认只监听本机（D14）**：两个端口默认都只监听 `127.0.0.1`，本地和远端一样。开不开放、开放到哪里、用不用 HTTPS，都由部署者自己决定（D18），Daemon 不强制、不检测。Daemon 启动时在日志里打印两个端口的监听地址。

分开端口的好处：防火墙、反向代理、限流可以按端口分别配置；管理面可以完全不暴露到公网，推理面不受影响；两套凭证在路由层面就隔离开，API Key 拿到管理端口也只会得到 404/401。

**经反向代理时的流式响应（D24）**：网络虽然交给用户（D18），下面几件事 Daemon 自己要做好，否则常见的反向代理会把流式响应弄坏：

- 流式响应带 `X-Accel-Buffering: no` 和 `Cache-Control: no-cache`，每个事件写完立即 flush，避免 nginx 一类的代理缓冲住整段回复。
- 已经开始向客户端输出后，如果上游超过 15 秒没有新内容，发一次心跳：OpenAI / Gemini 格式发 SSE 注释行（`: ping`），Anthropic 格式发 `event: ping`。避免代理因空闲超时断开（例如 Cloudflare 大约 100 秒）。还没开始输出时不发心跳，因为一旦写出响应头就不能再无感切换到下一个候选。
- 管理面的 SSE（`/api/v1/events`）同样处理。
- 日志、错误信息、请求记录里一律不出现管理 header 的值和 API Key，只记组名、key 名或前几位。

桌面端只需要记住管理面地址。推理面的对外地址 Daemon 自己无法知道（它在反向代理后面），所以由部署者用 `--public-url`（如 `https://api.example.com`）告诉 Daemon，桌面端从 `GET /api/v1/info` 的 `inferenceURL` 读取；没设置时返回监听地址。

### 4.2 管理 API 约定

- REST + JSON。状态推送（路由事件、用量增量、配置变更）用 SSE：`GET /api/v1/events`。
- **契约就是 Go 类型**：两端都是 Go，请求和响应结构放在共享包 `pkg/api`，`pkg/client` 是桌面端用的 Go 客户端。不需要 OpenAPI 生成代码；以后要对外开放 API 时再从类型导出。
- 握手：`GET /api/v1/info` 返回 `version`、`apiVersion`、`capabilities`（启用了哪些插件和能力）、`instanceId`、`hostname`。桌面端按 `apiVersion` 判断兼容性，按 `capabilities` 显示或隐藏功能。
- 兼容策略：同一主版本内只增不改；桌面端支持当前和前一个 `apiVersion`，这样远端实例晚于桌面端升级也能用。

### 4.3 鉴权（本地和远端是同一套流程）

**管理面：HTTP header 键值（D16）**

- Daemon 配置一组 header 名和值，请求必须带上这个 header 才能访问管理面：

  ```
  X-Birdie-Admin-Key: 3q9v…（随机 32 字节，base64url）
  ```

- **来源**，优先级从高到低：`--admin-header 'Name: value'`、环境变量 `BIRDIE_ADMIN_HEADER`、数据目录里的 `admin-header` 文件（0600）。都没有时，首次启动自动生成（默认名 `X-Birdie-Admin-Key`，值随机）写入该文件，并在日志里打印一次。header 名也可以自定义，方便配合反向代理的已有约定。
- **校验**：header 名不区分大小写（HTTP 规定），值做常量时间比较；不匹配一律 401，响应里不说明是名错还是值错。
- **多组（D16）**：`admin-header` 文件里每行一组，每组有名字（通常是设备名）、header 名和值，任意一组匹配即通过。首次启动生成一组 `default`。新设备的那一组可以用 `birdied admin-header add <name>` 生成，也可以由已接入的桌面端调用 `POST /api/v1/admin-headers` 生成后交给新设备；删掉一组就撤销了对应设备，其他设备不受影响。值只在生成时显示一次，文件里只存哈希（`--admin-header` / 环境变量传入的那组除外）。
- **轮换**：`birdied admin-header rotate <name>` 只换这一组，旧值立即失效；桌面端收到 401 时提示用户更新。
- **本地实例**：桌面端以同一用户身份直接读 `<data-dir>/admin-header`，用户不用手填。
- 管理 header 只用于管理端口；推理端口不认它。

**推理面：API Key（D17）**

- API Key 由管理 API 签发（`POST /api/v1/keys`）、列出、吊销，Daemon 只保存哈希。每个 key 有名字，可以限定能用的模型。
- 按各协议客户端的习惯，从这些位置读取：`Authorization: Bearer`（OpenAI、Claude Code 的 `ANTHROPIC_AUTH_TOKEN`）、`x-api-key`（Anthropic）、`x-goog-api-key` 或 `?key=`（Gemini）。
- 本地实例也要求 API Key，没有 magpie 那种“loopback 免 key”的例外。
- Agent 指向某个实例时，桌面端先为“设备名 / Agent”签发一个 key，再写进 Agent 配置；断开或切换实例时吊销（§3.1）。

**传输安全不归 Daemon 管（D18）。** 管理 header 和 API Key 在明文 HTTP 上可以被截获，远端部署应由用户用反向代理加 HTTPS（§4.4）。桌面端在管理地址是 `http://` 且不是本机地址时给一句提示，不阻止。

### 4.4 部署示例：Caddy 反向代理到容器

以下只是示例，birdie 不负责这部分，也没有实测。思路：容器不对外映射端口，只有 Caddy 对外，Caddy 自动申请证书并转发到容器。

```yaml
# docker-compose.yml
services:
  birdied:
    image: <birdied 镜像>
    environment:
      BIRDIE_LISTEN: 0.0.0.0:3425        # 容器内监听所有地址，只有同一网络的 Caddy 能访问
      BIRDIE_ADMIN_LISTEN: 0.0.0.0:3426
      BIRDIE_PUBLIC_URL: https://api.example.com
    volumes:
      - ./birdie-data:/data              # admin-header 文件也在这里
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
    reverse_proxy birdied:3425
}
admin.example.com {
    reverse_proxy birdied:3426
}
```

- 桌面端添加实例时填 `https://admin.example.com` 和 `./birdie-data/admin-header` 里的 header；Agent 会被写成 `https://api.example.com` 加签发的 API Key。
- 推理流和管理面的 SSE 都是 `text/event-stream`，Caddy 的 `reverse_proxy` 对这类响应会立即转发，不用额外配置。
- 管理面也可以不对公网开放：不写 `admin.example.com` 那段，只在内网或 Tailscale 上访问，或者用 SSH 端口转发。

## 5. 订阅账号（D10、D19、D20、D31）

### 5.1 接入方式与插件

订阅上游都由插件提供（§2.4）。账号接入只有一种方式：**新授权**（§5.2），本地实例和远端实例完全一样（D31）。

| 插件 | 阶段 | 说明 |
| --- | --- | --- |
| `birdie-plugin-codex`（ChatGPT / Codex） | M3 | 请求 ChatGPT 的 Codex 后端，自己刷新 token（参照 magpie `gateway/codex_*.go`、`provider/codex_*.go`） |
| `birdie-plugin-claude` | M4 | 订阅桥，见 §5.4 |

### 5.2 新授权（D19）

Daemon 通过插件自己走一遍厂商的登录，得到一份**独立的新会话**，和本机 Agent 的登录没有关系，所以不存在 refresh token 互相顶掉的问题。桌面端只负责“浏览器那一侧”：

```
桌面端 POST /api/v1/accounts/authorize {plugin, method}
  → Daemon 调插件 Authorize()，PKCE verifier 留在 Daemon
  → 返回 {authId, url, mode, userCode?, loopback?{port, path}, instructions}
  → 桌面端在本机浏览器打开 url，按 mode 走通用流程（§2.6）：
       mode=device：桌面端显示 userCode；Daemon 轮询厂商，结果经 SSE 推给桌面端
       mode=code：用户把浏览器里拿到的授权码交给桌面端
                  → POST /api/v1/accounts/authorize/{authId}/code
       mode=loopback：桌面端临时监听 127.0.0.1:{port}{path}，收到回调后
                  → POST /api/v1/accounts/authorize/{authId}/code
  → Daemon 调插件 Finish()，用授权码换 token，账号变成 ready
```

- token 和 PKCE verifier 只存在于 Daemon，桌面端只经手一次性的授权码。
- 厂商的回调地址固定为 `localhost` 时（例如 Codex CLI 的登录回调），浏览器跳回的是**桌面端这台电脑**的 localhost，所以插件用 `loopback` 方式并给出端口和路径：桌面端在授权期间临时监听，拿到授权码后转给 Daemon；端口被占用时退回“让用户粘贴地址栏里的 URL”。端口来自插件声明，桌面端没有任何厂商相关的硬编码。
- 厂商提供设备码登录时优先用 `device`（Codex CLI 有设备码登录方式，M3 实现前核实细节）。
- 同一个账号在不同实例上各授权一次，是互相独立的会话，不做跨实例判重。

### 5.3 不做“导入本机账号”（D31）

v6–v10 曾设计过“把本机 Agent 已登录的账号移交给本地实例”。v11 删除，原因：

- **安全**：插件不能在桌面端里放代码（D30），导入就只能由插件声明凭证位置、桌面端照着读。恶意插件可以借此让桌面端读出任意文件，即使有路径限制和确认框，也是整个设计里最敏感的一处。
- **token 冲突**：导入的账号和本机 Agent 共用同一份 refresh token，一方刷新后另一方可能失效，所以才需要“移交”。新授权得到的是独立会话，没有这个问题。
- **简化**：少一个 API（`/api/v1/accounts/import`）、少一个插件方法（`Import`）、少一套移交和收回状态。

结果：

- 桌面端不读取任何 Agent 的登录信息或凭证文件；Agent 接入只改写 Agent 的配置（端点、key、模型）。
- 用户本机的 Agent 登录保持原样，和 Daemon 里的账号互不影响。授权完成后，桌面端可以提示“让 Codex 使用这个账号的模型”，走 §3.1 的通用流程。
- 以后真有需求再加回来，届时重新评估安全设计。

### 5.4 Claude 订阅桥（M4）

**更正（v6）**：v3 写的“第一期只做 `claude -p` stream-json，跨轮次复用进程后置”不可行，原因：

- **工具调用要求进程一直活着。** Agent 的工具经 MCP 桥接给 `claude`。`claude` 调工具时，Daemon 要把 tool_use 返回给 Agent，等 Agent 下一个 HTTP 请求带回 tool_result，期间 `claude` 进程必须挂着这次调用。一轮对话里的多次请求本来就要落到同一个进程上。
- **不复用就要每次重放整段历史。** 新进程会把整段历史拼成一条消息发出去，提示缓存全部失效；一次编码任务几十轮工具调用，每轮都重写缓存，又慢又费额度。magpie 远端场景还专门用 `--resume` 避免重发历史。

所以 Claude 订阅桥的最低要求是：按会话找回进程、挂起工具调用、超时回收、限制并发进程数、`--resume` 接续。magpie 这部分设计文档有 2,800 多行，代码 9k 行以上，M4 前单独做一次设计评估。

其他要点（M4 时细化）：

- 参照 magpie，不直接拿 OAuth token 调 Anthropic API，而是在 Daemon 所在机器运行官方 `claude` 程序，token 经 `CLAUDE_CODE_OAUTH_TOKEN` 传入，配置目录放在 Daemon 数据目录里。这是插件自己的上游执行器，不算 Agent 接入，不违反 D2。
- 远端新授权的候选做法：`claude setup-token` 式的授权码流程，得到长期、只有推理权限的 token；代价是拿不到套餐信息和 5 小时 / 周窗口，额度要从回复的限流头里读（参照 magpie `provider/claude_setup_token.go`）。
- 远端主机的出口地区如果不在 Anthropic 支持范围，请求会失败，Daemon 不检测（D18），错误原样显示。

### 5.5 Claude Code 运行时（D15，M4）

首次接入 Claude 账号时，Daemon（`claude` 插件）自动准备 Claude Code，不需要用户另外操作：

1. **检测**：先找机器上已有的 `claude`（PATH 中，版本不低于 birdie 支持的最低版本），再找 Daemon 自己下载过的副本（`<cache>/claude-code/<version>/`）。都没有就下载。
2. **下载**：来源与 Anthropic 官方安装脚本（`claude.ai/install.sh`）相同，按发布清单里的 SHA-256 和文件大小校验，不符合就丢弃。Linux 区分 glibc 和 musl 构建（参照 magpie `internal/libc`）。下载遵循标准的 `HTTPS_PROXY` 等环境变量。副本放在 Daemon 的缓存目录，不进 PATH。不打包进 Docker 镜像，避免再分发 Anthropic 的二进制。
3. **进度**：接入接口立即返回，账号状态是 `preparing`；下载进度通过通用的 SSE `plugin.progress` 事件推给桌面端（§2.6），完成后变成 `ready`。失败时为 `needs-runtime`，桌面端显示原因和“重试”。
4. **保持更新**：只对 Daemon 自己下载的副本生效。每 6 小时检查一次，校验后切换；旧版本延后删除。启动 `claude` 时设置 `DISABLE_AUTOUPDATER=1`。
5. **管理 API**：`GET /api/v1/runtimes/claude-code`，`POST /api/v1/runtimes/claude-code/install`。

### 5.6 安全

| 问题 | 处理 |
| --- | --- |
| 传输 | 授权码只走管理端口，带管理 header；远端加密由用户的反向代理负责（D18），桌面端对非本机的 `http://` 地址给出提示 |
| 存储 | Daemon 端加密存储（密钥在数据目录，0600），原子写；API 响应永远不返回凭证原文 |
| 厂商条款 | 订阅上游都是社区插件，主仓库和官方产物都不含订阅代码（D27）；插件可以运行时关闭，默认不启用，启用和授权时都有安全提示（§2.5）。远端实例用数据中心 IP 发请求，更容易触发厂商风控；新授权时的确认框里写明，由用户自行判断 |

## 6. 生命周期

### 6.1 本地 Daemon

- 安装成**用户级服务**：macOS 用 launchd，Linux 用 systemd `--user`，Windows 用任务计划。关掉桌面端，网关继续运行，Agent 不会断。
- 桌面端启动时读 `<data-dir>/admin-header`，探测管理端口 `127.0.0.1:3426/api/v1/info`：
  - 没装：引导安装服务；
  - 版本比桌面端旧：桌面端安装包里带同版本的纯净版 `birdied`，提示升级。**如果本地实例是自定义构建**（`/api/v1/info` 的 `build=custom`），桌面端不会用纯净版覆盖它，否则插件会消失；而是提示用户用新版本重新构建，并给出对应的 `docker build ... --target bin` 命令（方式 B，插件列表取自当前实例），本机有 Go 时也给出 `birdie-build` 命令。安装本地 Daemon 时，也可以选“使用我自己构建的 birdied”，指定二进制路径。升级时等没有进行中的请求再重启（参照 magpie 的并发检查 `/v1/magpie/concurrency`），最多等一个上限时间，超时后由用户决定立即重启还是稍后；不做监听 socket 交接（D25）。重启期间约一两秒连不上，Agent 一般会自己重试。
- 只用远端实例的用户可以不装本地 Daemon。

### 6.2 远端 Daemon

- 分发形式：单二进制、Docker 镜像、systemd unit，官方提供的都是纯净版（D27）。要用订阅插件就自己构建二进制或镜像（§2.4）。
- 网络由用户负责（D18）：要不要对外开放、要不要 HTTPS、走什么反向代理，都由部署者决定，示例见 §4.4。
- Docker 镜像在容器内默认监听 `0.0.0.0`（容器内的 `127.0.0.1` 无法从容器外访问），暴露范围由 compose 网络或端口映射决定。
- 升级独立于桌面端，靠 §4.2 的兼容策略保证可用。

### 6.3 Agent 直连目标实例

第一期让 Agent **直连**目标实例：配置里直接写该实例的推理地址和 API Key（§3.1）。网络不通时 Agent 不可用，这是已知限制。“经本地 Daemon 转发”（Agent 固定指向本地 Daemon，本地 Daemon 把各远端当作上游）留到 M4，它同时解决“单个 Agent 混用多个实例”。

## 7. 仓库布局（建议）

一个 Go module（Go 1.27.x，MyGo 的要求）。

```
birdie/                     # 主仓库：不含任何订阅代码
├── cmd/
│   ├── birdied/            # 干净版 Daemon：只调用 birdied.Main()
│   ├── birdie-build/       # 构建工具（对应 xcaddy），构建时打印安全提示
│   └── birdie-desktop/     # 桌面端入口（MyGo）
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
│   ├── plugin/             # 插件接口、注册表、公共类型（插件唯一能依赖的部分）
│   │   └── plugintest/     # 插件一致性测试
│   ├── api/                # 管理 API 的请求和响应类型（契约）
│   ├── client/             # 管理 API 的 Go 客户端
│   └── edit/               # 保格式编辑（移植自 magpie）
└── docs/

birdie-plugin-codex/        # 独立仓库，社区插件（M3）
birdie-plugin-claude/       # 独立仓库，社区插件（M4）
```

依赖规则（用测试守住，参考 magpie 的 `TestPluginsImportOnlyCore`）：

- `internal/daemon` 不 import `internal/desktop`（尤其是 Agent 接入代码 `internal/desktop/localhost`）。`claude` 插件运行 `claude` 是它自己的上游执行器，不算 Agent 接入（§5.4）。
- 主仓库不 import 任何插件；插件只依赖主仓库的 `pkg/`（Go 的 `internal` 规则保证），插件之间不互相 import。
- `internal/desktop` 不 import `internal/daemon`，只能通过 `pkg/client` 访问 Daemon。
- `birdied` 的二进制里不包含 MyGo 和组件库（用 `go list -deps` 检查）。

## 8. 分期

| 阶段 | 内容 | 完成标准 |
| --- | --- | --- |
| M1 Daemon | `birdied`：推理面核心、**只支持 API Key 类 provider**、路由组、用量、管理 API v1（独立端口）、管理 header（多组）和 API Key 认证、运维子命令；`pkg/plugin` 接口和注册表、`pkg/birdied.Main()`、`birdie-build` 构建工具（先不接任何订阅） | 手动配置 Agent 后能用；用 curl 加管理 header 能完成所有管理操作；`birdie-build` 能编进一个示例插件 |
| M2 桌面端 + 本地 | MyGo + Onevra 壳、`desktop/ui` 封装、主要页面、本地 Daemon 的安装和升级、本地 Agent 管理（4 个 Agent）；Windows 和 Linux 实机检查 | 新用户只用桌面端就能完成安装、添加 provider、接入 Agent |
| M3 多实例 + Codex | 多个远端实例的管理、跨实例模型选择器、Agent 在实例间切换（API Key 签发与吊销）、Docker 镜像和 Caddy 部署示例文档；`birdie-plugin-codex` 独立仓库：新授权（本地和远端，含设备码 / 粘贴授权码 / 本机回调三种通用流程）；`plugintest` 一致性测试；插件的确认、启用和各处安全提示（§2.5）；桌面端识别自定义构建；`build/Dockerfile`（镜像和任意平台二进制两种产出） | 一个桌面端同时管理本地和两个以上远端实例；不同 Agent 分别使用不同实例的模型；Codex 账号在本地和远端都完成新授权并正常对话；官方产物 `go version -m` 中没有任何插件模块；自定义构建的插件在所有者确认前不提供服务 |
| M4 Claude 与扩展 | `birdie-plugin-claude`（订阅桥，先做设计评估）、Claude Code 运行时；经本地 Daemon 转发（含单个 Agent 混用多个实例，D26）、本地会话解析等按需推进 | Claude 账号在本地和远端都能接入并完成带工具调用的多轮任务 |

## 9. 待决策事项

已决：D1–D31（见 §0；D6 被 D19 取代，D9、D21 被 D31 取代）。v8 提出的“`birdie-build` 自动下载 Go 工具链”由 D29 取代，不再需要。

仍待决策：

1. 桌面端是否做“构建自定义 Daemon”的向导：检测到本机有 Docker 时，用户勾选插件、确认安全提示，向导代为执行方式 B 并把产出设为本地实例的 `birdied`。建议看用户反馈再定，第一期只在界面上给出可复制的命令。
