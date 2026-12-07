# 打包、发版和自动更新

M2 计划 §8 的实际做法（W11）。安装包由 MyGo 的 `mygo build` 生成，配置是仓库根的 `mygo.config.ts`；发版由 `.github/workflows/release.yml` 在推 `v*` tag 时完成。

## 安装包里有什么

| 平台 | 产物（`dist/<os>-<arch>/`） | 装在哪 | 更新 |
| --- | --- | --- | --- |
| macOS（arm64、amd64） | `birdie.app`、`birdie-<版本>-<arch>.dmg`、`install.sh` | `/Applications` 或 `~/Applications` | 应用自己更新 |
| Windows（amd64、arm64） | `birdie-setup-<版本>-<arch>.exe`（NSIS）、`install.ps1` | `%LOCALAPPDATA%\Programs\birdie`，不要管理员权限 | 应用自己更新 |
| Linux（amd64、arm64） | `birdie-<版本>-linux-<arch>.tar.gz` 加 `install.sh`、`.deb`、`.rpm` | `install.sh` 装在 `~/.local/birdie.app`；包装在 `/opt/birdie` | `install.sh` 装的应用自己更新；包管理器装的由包管理器升级（MyGo 的 `Updater.Enabled` 为假） |

- **`birdied`**：安装包里带着同一版本的纯净版 `birdied`（§5.1）。`mygo build` 之前，`scripts/bundle-birdied.sh <版本> <平台>…` 为每个目标平台交叉编译（`CGO_ENABLED=0`、`-trimpath`，`-X …/buildinfo.Version=v<版本>`），放到 `resources/<os>-<arch>/bin/`：Windows 上是 `birdied.exe`（控制台程序，给终端用）和 `birdiedw.exe`（`-H windowsgui`，任务计划运行它，见 [daemon-server.md](daemon-server.md)），其余平台是 `birdied`。MyGo 只把目标平台的目录装进包里（macOS 在 `Contents/Resources/bin/`，其余在可执行文件旁边的 `bin/`），和应用一起签名。这些二进制不进仓库。
- **检查**：MyGo 在缺了某个平台的 `resources/<os>-<arch>/` 时只提示一句、照样出包，那样的包装不了本地 Daemon。`scripts/check-package.sh <版本> dist <平台>…` 确认每个包（Linux 还有归档）里都有 `birdied`，版本对：能在本机运行的直接运行 `birdied version`，其余在二进制里找版本字符串。
- **图标**：`resources/icon.png`（正式版）和 `resources/icon-dev.png`（`mygo dev` 的应用，石板灰，不进安装包），1024×1024，由 `go run ./internal/desktop/ui/icongen` 从 `internal/desktop/ui/icon.go` 画出：圆角方块上一只白色的鸟，只用几何形状拼成。托盘用同一只鸟的黑色模板图（`ui.Mark`）。`TestIconFilesUpToDate` 确认仓库里的文件和代码一致。
- **Linux 依赖**：GTK 3（MyGo 默认）和 `libsecret-1-0`（存管理 header；没有 Secret Service 时退回 0600 文件，§4.3）；原生界面不需要 WebKitGTK（`linux.webview: false`）。推荐装 `fonts-noto-cjk`（没有中文字体时用内嵌的兜底字体）和 AppIndicator（托盘；没有托盘时关闭窗口就退出）；包格式写不了“推荐”，只写在这里。不生成 Arch 的 PKGBUILD（`linux.formats: ["deb", "rpm"]`）。

## Windows 的卸载钩子

`windows.installerInclude` 指向 `packaging/windows/installer.nsh`。它的 `customUnInstall` 在卸载程序删掉安装目录之前（MyGo 已经先关掉了正在运行的 birdie）经 `nsExec` 运行 `birdie.exe --uninstall-cleanup`（[desktop-shell.md](desktop-shell.md)）：还原所有 Agent、吊销 key，删掉本地 Daemon 的任务计划和 `bin\`、管理 header 和桌面端的数据，保留 Daemon 的数据。失败时显示它的输出，问要不要照样卸载；静默卸载（`/S`）照样卸载。

MyGo 的安装程序装新版本时不运行旧版本的卸载程序（和 electron-builder 不同），自动更新也不运行安装程序，所以只有真的卸载才会走到这一步。

## 自动更新

- **签名密钥**：`mygo keygen` 生成的 Ed25519 密钥对。公钥写在 `mygo.config.ts` 的 `updates.publicKey`；私钥只在仓库 secret `MYGO_UPDATER_PRIVATE_KEY` 里，另有离线备份（生成它的机器上 `~/Library/Application Support/mygo/update-keys/birdie/`，需要另存到密码管理器）。私钥丢了，已经装上的应用就再也收不到更新。和系统的代码签名无关：Windows 不签名也照常能更新。
- **桌面端**（`internal/desktop/app/updates.go`）：启用 MyGo 的更新插件，用原生界面画更新窗口（`updater/native`，Linux 上不需要 WebKitGTK）。启动 10 秒后在后台检查一次，之后每天一次；托盘菜单和设置页“关于”里有“检查更新…”（没有托盘的 Linux 桌面上设置页是唯一手动检查的地方）。窗口的文字跟着应用的语言。dev 构建和包管理器装的应用不在后台检查。
- **预发布版本**：设置页的“接收预发布版本”调用 `mygo.Updater.SetPrereleases`，选择记在 `prefs.json`，启动时重新设置。打开后检查的是版本最高的非草稿 Release；关掉不会降级。
- **更新只换桌面端**（连同资源目录里的 `birdied`）。本地 Daemon 不跟着自动换：桌面端每 30 秒的探测发现安装包里的 `birdied` 和服务运行的那份不同（比文件哈希），就提示升级（[daemonctl.md](daemonctl.md)）。

## 发版 workflow

`.github/workflows/release.yml`，结构照 litemd 的 `build.yml`：

1. **prepare**：tag 必须是 `vX.Y.Z` 或带后缀（MyGo 的更新清单里写死 `releases/download/v<版本>/…`）。更新说明是上一个 `v*` tag 以来的提交标题；建草稿 prerelease（已发布的 Release 不再改动）。
2. **build**：三个平台并行，macOS 在 macOS runner 上（`darwin/arm64,darwin/amd64`），Windows（`windows/amd64,windows/arm64`，NSIS 用 apt 装）和 Linux（`linux/amd64,linux/arm64`）在 Linux runner 上。没有更新私钥直接失败。说明写成本次构建里临时的 `CHANGELOG.md` 的一节交给 MyGo（更新窗口里显示）。`bundle-birdied.sh`，`mygo build -upload`，`check-package.sh`，macOS 再 `codesign --verify --deep --strict`（公证过的还 `stapler validate`）。各平台的纯净版 `birdied` 打成 `birdied-<版本>-<os>-<arch>.tar.gz`（Windows 是 `.zip`）一起上传（D29）。
3. **publish**：把 `birdied` 归档的校验和补进 `SHA256SUMS`（每个平台上传时 MyGo 都会合并重传它，所以放在最后），草稿发布为 prerelease，不设为 latest。验证后手动 `gh release edit vX.Y.Z --prerelease=false --latest` 转正。

**macOS 签名**照 litemd：`APPLE_CERTIFICATE` 导进临时钥匙串，签名身份按 `APPLE_TEAM_ID` 从证书里读，`notarytool store-credentials` 存公证凭据，再把 `MACOS_SIGNING_IDENTITY`、`NOTARY_KEYCHAIN` 写进环境给 `mygo.config.ts` 读，跑完删掉钥匙串。五个 Apple secret 都没有时，**预发布版**的 macOS 包是 ad hoc 签名、不公证，Release 说明里写明用 `curl` 下载更新归档解压到 `~/Applications`（`curl` 不加隔离标记，能直接打开），或者给浏览器下载的磁盘映像去掉隔离标记。不能写 `install.sh`：它在 macOS 上只装 latest、不接受归档，而预发布版不是 latest；**正式版**直接失败；只有一部分时失败。

**试运行**：手动运行 workflow、tag 留空，用当前分支按 `0.0.0-dryrun.<序号>` 构建三个平台（也写更新清单），安装包作为这次运行的产物，不建 Release，默认不签名。勾上 `sign` 时 macOS 照发版那样导入证书、签名并公证——打 tag 之前验证签名配置用这个，勾了却没有 secret 直接失败。改了 workflow 或打包配置后，打 tag 之前先试运行一次。

**M1 的 `release check`**（[build.md](build.md)）在同一次推送的 CI 里照常运行。

## 每次推送的检查（`ci.yml`）

- `package (macOS)`：打 `darwin/arm64` 的 `.app` 和 `.dmg`，`check-package.sh`，`codesign --verify --deep --strict`（包括里面的 `birdied`）。
- `package (Windows and Linux)`：打 `windows/amd64` 的安装包和 `linux/amd64` 的归档、`.deb`、`.rpm`，`check-package.sh`。
- `installer (windows)`：在 Windows runner 上静默安装（`/S`），确认装在 `%LOCALAPPDATA%\Programs\birdie`、带 `birdied.exe` 和 `birdiedw.exe`、版本对；放几个桌面端数据目录的标记文件，静默卸载，确认安装目录和桌面端的数据目录都没了（证明卸载钩子运行了 `--uninstall-cleanup`）。

## 本机试过的

- `mygo build -platform darwin/arm64,windows/amd64,linux/amd64`（本机装了 `makensis`）：三个平台都出包，`check-package.sh` 通过；只编了两个平台的 `birdied` 时它报出缺的那个，版本不对时也报错。
- 打包出来的 macOS 应用（正式版身份，`MYGO_INSPECTOR=1` 加 `-tags e2e` 构建以便自动化操作）：向导里安装本地 Daemon，用的是包里的 `birdied`（版本和构建时给的一致），服务是 `io.github.jorben.birdie.daemon`、端口 3525/3526，管理 header 存进了系统钥匙串（不是兜底文件）；设置页“检查更新…”打开原生的“软件更新”窗口（还没有发布过带更新清单的 Release，报 404）。退出后运行 `--uninstall-cleanup`：服务、plist、钥匙串条目、桌面端的数据都删掉了，Daemon 的数据保留；什么都没装时运行它也成功退出。
- `mygo build -debug` 的应用 `mygo.IsDev()` 为真（MyGo 只在非 debug 的构建里写入 production 标记），自动化验证正式版身份时要用 `MYGO_INSPECTOR=1` 而不是 `-debug`。

## `v0.2.0-rc.1`（2026-12-07）

- 推 tag 后 `release.yml` 四个作业全部成功：草稿、三个平台构建和上传、发布为 prerelease（不是 latest，`releases/latest` 仍是 404）。资产：六个平台的安装包和更新归档、六份签名的更新清单、`deb`、`rpm`、纯净版 `birdied` 归档、`install.sh`、`install.ps1`、`SHA256SUMS`。没有 Apple secret，macOS 是 ad hoc 签名，说明里附了安装方法；第一版说明里写的 `install.sh` 在 macOS 上装不了预发布版，已改正（Release 正文和 workflow）。
- **macOS**（本机，arm64）：`curl` 下载更新归档、按 `SHA256SUMS` 校验、解压到 `~/Applications`：`spctl` 拒绝（ad hoc，预期），但没有隔离标记，能直接打开；以正式版身份运行（`version=0.2.0-rc.1 dev=false`），包里的 `birdied` 是 `v0.2.0-rc.1`。
- **Linux**（Ubuntu 24.04 容器，arm64，普通用户）：`sh install.sh <归档>` 装到 `~/.local/birdie.app` 并注册桌面入口，`xvfb-run` 下以正式版身份启动，没有托盘宿主时按“关闭即退出”处理；`deb`（root）的依赖是 `libgtk-3-0 | libgtk-3-0t64, libsecret-1-0`，`apt-get install` 能解析，装在 `/opt/birdie`，`birdied` 版本对。
- **Windows**：CI 的 `installer (windows)` 在 Windows runner 上静默安装、检查、静默卸载（每次推送都跑）；实机检查（非管理员账户、Defender、登录后自动启动）是 W12 的事。

## `v0.2.0-rc.2` 和自动更新（2026-12-07）

`rc.2` 同样由 `release.yml` 发布为 prerelease。自动更新的检查：装好 `rc.1`，打开自动下载（`updater.json` 的 `automaticChecks`、`automaticDownloads`），先关着“接收预发布版本”运行，再打开运行。

| 平台 | 在哪 | 关着 | 打开 |
| --- | --- | --- | --- |
| macOS arm64 | 本机，`~/Applications/birdie.app` | 不动，仍是 `rc.1` | 检查（记下 `lastCheck`）、下载，退出后换成 `rc.2`；签名校验通过，再启动是 `version=0.2.0-rc.2` |
| Linux arm64 | Ubuntu 24.04 容器，`install.sh` 装的 `~/.local/birdie.app`，`xvfb-run` | 不动 | 换成 `rc.2`，`bin/birdied` 也是 `v0.2.0-rc.2`，再启动是 `rc.2` |
| Windows amd64 | CI runner，`update-check.yml`（手动运行，`from`、`to` 两个版本） | 不动 | 换成 `rc.2`，再启动是 `rc.2` |

Windows 第一次没有更新、也没有记下 `lastCheck`：打开预发布版本后，MyGo 查的是 GitHub API（不带 token，每个 IP 每小时 60 次），runner 共用的出口 IP 额度用完了。`update-check.yml` 现在先打印剩余额度（第二次运行时剩 9 次，更新成功）。用户的应用每天查一次，碰到额度用完的可能很小，碰到时这次检查失败，下次照常。

## macOS 签名和公证（2026-12-07）

用户加上五个 `APPLE_*` secret 之后，手动运行 workflow、tag 留空并勾上 `sign`（`0.0.0-dryrun.4`）：证书导进临时钥匙串，签名身份按 `APPLE_TEAM_ID` 从证书里读出来，`darwin/arm64` 和 `darwin/amd64` 的 `birdie.app` 和 `.dmg` 四件都公证成功（每件 20–25 秒），`codesign --verify --deep --strict` 和 `xcrun stapler validate` 对两个 `.app` 都是 `valid on disk`、`satisfies its Designated Requirement`，跑完临时钥匙串删掉。`v0.2.0-rc.1`、`rc.2` 发在加 secret 之前，仍是 ad hoc 签名；正式版 `v0.2.0` 会走这条路径。
