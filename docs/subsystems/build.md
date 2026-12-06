# 子系统：`birdie-build` 与发版检查

> 代码：`cmd/birdie-build`（只用标准库和 `go` 命令）、`.github/workflows/ci.yml` 的 `release check`。依据：[architecture.md](../architecture.md) §2.4、§2.5，[M1 计划](../m1/01-plan.md) §9.3、§9.4。

## 用法

```sh
birdie-build --birdie v0.4.0 \
  --with github.com/<org>/birdie-plugin-codex@v0.3.1 \
  --with github.com/<org>/birdie-plugin-x=../birdie-plugin-x \
  --out ./birdied
```

| 参数 | 说明 |
| --- | --- |
| `--birdie` | 主仓库的版本（tag、`latest` 或分支名），或**本地检出的路径**（发版前联调）。不写时用 `birdie-build` 自己的版本（`go install …/cmd/birdie-build@vX` 装出来的就是 `vX`）；从检出的仓库编译的 `birdie-build` 没有版本，必须写 |
| `--with` | 插件：`module@version`、`module`（latest）或 `module=<本地路径>`；可以重复。插件的包必须在 module 的根目录 |
| `--out` | 输出的二进制，默认 `./birdied`（目标是 Windows 时 `./birdied.exe`） |
| `--accept-community-plugins=yes` | 非交互运行且有 `--with` 时必须带 |

目标平台跟随 `GOOS`、`GOARCH`；构建一律 `CGO_ENABLED=0`（D30）。退出码：0 成功，1 失败，64 参数错误。

## 做了什么

1. 在临时目录写 `go.mod`（`module birdie.build/birdied`）和只 import 插件、调用 `birdied.Main()` 的 `main.go`。
2. `--birdie` 是本地路径时，主 module 和 `pkg/plugin` **都** `replace` 到本地（§9.4 的本地联调）；`module=<路径>` 形式的插件也 `replace`。其余的用 `go get` 解析版本，再 `go mod tidy`。子进程一律 `GOWORK=off`，不受调用者的 `go.work` 影响。之后只对主 module 和各插件 `go list -m` 取选中的版本，不列 `all`：主 module 从 M2 起 require 了只给桌面端用的第三方模块（MyGo 等），列 `all` 要下载它们的元数据，而 `birdied` 一个都不链接。
3. 构建前检查（见下）。
4. 列出插件（解析后的模块和版本）和风险说明，要求确认（D25）。终端里输入 `yes`；非交互（stdin 不是终端，或是 `/dev/null`）时必须有 `--accept-community-plugins=yes`，否则失败，什么都不构建。
5. `go build -trimpath`。没有 `--with` 时直接编主仓库的 `cmd/birdied`：二进制和官方的纯净版一样，`GET /info` 报 `build: official`。
6. 把生成的 `go.mod`、`go.sum`、`main.go` 留在 `<out>.build/`，用于复现。

## 构建前检查

| 检查 | 做法 |
| --- | --- |
| 插件不依赖主 module | 对每个插件的包跑 `go list -deps`，任何包来自 `github.com/jorben/birdie`（`pkg/plugin` 是另一个 module，不算）就失败，列出是谁 import 了什么。看的是**包**的依赖图：模块之间的 `require` 不会把代码编进来。测试插件 `test/fakeplugin` 的 `go.mod` 为了它的测试 `main` require 了主 module，但插件包本身只 import `pkg/plugin`，所以通过 |
| 用的就是要的 birdie | 插件的 `go.mod` 可以 require 更新的主 module，最小版本选择会悄悄换成它。`--birdie` 是具体的版本号而解析出来的不同时失败，说明是谁 require 了哪个版本 |
| `pkg/plugin` 次版本一致（v0 规则） | 从 `go mod graph` 取被选中的主 module 版本和每个插件各自 require 的 `pkg/plugin` 版本，`vX.Y` 不同就失败 |

## 和计划不同的地方

- **生成的文件放在 `<out>.build/`**，不直接放在输出目录：`--out ./birdied` 时把 `go.mod` 写进当前目录，会让当前目录变成一个 Go module。
- **`build/Dockerfile` 和 `build/VERSION`（D30）没有做**：Docker 镜像和桌面端的构建向导都在 M3，而且 Dockerfile 里的 `go install …/cmd/birdie-build@$V` 要等主仓库打出第一个 tag 才能运行。

## 发版检查（§9.4）

- **每次推送**：CI 脱离 `go.work` 编译主 module（`go.mod` 里 require 的 `pkg/plugin` 必须是存在的 tag）。
- **推主仓库的 `v*` tag 时**（`release check` 任务）：
  - `go.mod` require 的 `pkg/plugin` 不是 `v0.0.0`，而且 `pkg/plugin/<那个版本>` 的 tag 存在；
  - `test/fakeplugin` require 的 `pkg/plugin` 和主 module 一致；
  - 用 `birdie-build --birdie <tag>` 从模块代理构建纯净版，`go version -m` 里的主 module 是这个 tag，`birdied version` 报这个版本。

2026-12-06 用预发布 tag `v0.1.0-rc.1` 实际跑过一次，全部通过。

## 测试

`cmd/birdie-build/main_test.go`，全部是本地模块，`GOPROXY=off`：

- `--with` 的解析，`vX.Y` 的取法；
- 编进测试插件：
  - 没有 `--accept-community-plugins=yes` 时失败、不产出二进制；
  - `go version -m` 里有插件模块，主 module 和 `pkg/plugin` 都 `=>` 到本地，`CGO_ENABLED=0`；
  - `birdied version` 报 `custom`；
  - `<out>.build/` 里有 `main.go`、`go.mod`；
- 纯净版：二进制里没有插件，报 `official`、版本 `dev`；
- 插件 import 了 `pkg/api` 时拒绝，插件要 `pkg/plugin` v0.2.0 时拒绝；`--birdie` 不是检出目录、`--accept-community-plugins` 不是 `yes` 时报参数错误。

birdied 这边配合改了一处：主 module `replace` 到本地目录时（本地联调构建），版本报 `dev`，不报 `v0.0.0-…` 的占位版本。
