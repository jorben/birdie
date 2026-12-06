# magpie LESSONS 摘录（M2 相关）

> 来源：magpie 快照 `6dbd6e5` 的 `LESSONS.md`、`docs/code-standards.md`，以及 `docs/subsystems/agent-wiring.md` 的“约束”一节和 `internal/daemon`（launchd、systemd）里写在注释中的教训。M1 的摘录（[../m1/03-lessons.md](../m1/03-lessons.md)）只覆盖 Daemon，那里的“状态文件”“并发与测试写法”“CI 与平台”三节对桌面端同样适用，这里不重复，只补桌面端特有的。
> 每条先写规则，再写 magpie 里出过的事，最后写落在 M2 计划（[01-plan.md](01-plan.md)）的哪里。原文是英文，编号（`#1234`、提交号）指 magpie 仓库。

## 1. Agent 配置的读写与还原（W2、W7、W8）

| 规则 | magpie 的教训 | birdie 里落在哪 |
| --- | --- | --- |
| **只删自己写的东西**：Agent 配置里别的键一概不动；同步、换模型时把自己的那块盖在已有内容上，自己不写的键留着 | 各家配置里用户自己加的字段（Qoder 的超时、Hermes 的 `key_cmd`、OpenCode 模型上的 variant）被同步冲掉，一家一家补了 `*Kept`；每个都配一条 `Test<Agent>KeepsTheUsersSettings` | §7.1“只改自己的键”；W8 每个 Agent 一条“用户自己加的键在接入、同步、断开后都还在”的测试 |
| **永远不让自己的默认值盖过用户自己设的值**（code standards） | 一次升级把所有没写 `settled` 的 `plugins.yml` 从 Essentials 改成 All，用户自己选的也被改了（#2749） | §7.3 第 3 步：接入前显示当前指向哪里；声明引擎写入前比较原值，原值不是 birdie 写的就进 stash，不静默覆盖 |
| **把用户的文件改成可写的副本时，测“用户改了它，再同步一次”** | “技能以副本提供”在下次启动时撤销了用户自己的修改 | §7.1 的还原规则（文件被改过时只还原 birdie 的键）；§9“还原”一行的第二种情况 |
| **格式坏的文件拒绝编辑，不在解析了一半的文档上改** | JSON/JSONC 解析失败时照样写回，丢了内容；现在解析失败时原文件不动 | W2：`pkg/edit` 移植时保留这条，测试覆盖“文件是坏的 JSON / TOML”时原样不动并报错 |
| **带 BOM 的文件读时去掉、写时保留** | PowerShell、记事本保存的 `settings.json`、`config.toml` 带 UTF-8 BOM，读不出来（#1534） | W2 的 fixture：BOM、CRLF、注释、尾逗号 |
| **一个命令绝不把不认识的参数或值当作要写的数据** | `magpie snow --help` 把 `--help` 当成模型名写进了用户的配置（#1457） | 桌面端的 `--check-agent`、`--uninstall-cleanup` 遇到不认识的参数直接报错退出；声明里不认识的字段整份拒绝（§7.2） |
| **删除或覆盖一份在用的凭证前，找出所有能匹配同一个键的记录** | 按显示名匹配账号，两个席位共用显示名，删一个把两个都删了 | 按名字清理 API Key 时 id 必须唯一，非内置声明的 key 名加 `ext-` 前缀（§7.2） |
| **装好之后环境可能盖过配置**：配置写对了不等于 Agent 在用 | magpie 用 `bypassed` 漂移（读 Agent 的会话文件）发现 shell 里导出的变量盖过了配置 | §7.3“接入有没有生效”：按 key 的 `lastUsedAt` 显示最近一次请求 |
| **端口一变，所有已接入的 Agent 都要改** | magpie 的 `OnGateway` / `Rewire`：网关换端口后把新地址写进每个已接入的 Agent，否则全部连不上 | §7.3“接入之后保持同步” |
| **只读环境变量的 Agent 不要动用户自己的配置文件** | 把 `modelProvider: "gemini"` 写进 agy 的 `settings.json` 后，所有 agy 都改走 API key，远程控制等依赖 Google 登录的功能全没了 | §7.2 的 `launch` 接入方式、§7.4 的 agy 一行 |
| **只有自己写的那几行能进 shell 的启动文件，并有成对的标记** | agy 的 shell 函数夹在 `# >>> magpie agy >>>` 和 `# <<< magpie agy <<<` 之间，只有这几行由 magpie 写和删；要覆盖 zsh（`ZDOTDIR`）、bash、fish、PowerShell | §11 第 2 条：shell 函数默认不写，用户勾选才写；写的时候照这个做 |

## 2. 用户级服务（W4）

| 规则 | magpie 的教训 | birdie 里落在哪 |
| --- | --- | --- |
| **macOS 的 launch agent 用 `ProcessType` = `Standard`，不用 `Background`** | `Background` 会被系统降速，而网关在交互式 Agent 的请求路径上；#2961 改成 `Standard`，同一天另写了迁移，把已经装上的旧 plist 也改掉 | §5.2 的 macOS 一行加上；plist 还要 `KeepAlive.SuccessfulExit=false`、`ThrottleInterval` |
| **修好的只对新装的生效时，要写明已经装上的怎么办** | 同上：只改了新写的 plist，已装的旧 agent 没人管，第二个提交才补上 | W4：服务定义带版本标记，桌面端启动时发现旧版本的定义就重写（和 §5.4 的探测一起做） |
| **`systemctl --user` 不可用时说清楚为什么** | 没有 systemd、WSL 没开 systemd、经 `su`/`sudo` 进来的会话没有用户总线：每种给出具体的下一步 | §5.2 的 Linux 一行：不支持时界面说明原因（区分这三种） |
| **systemd 的用户服务随最后一次登出停止** | magpie 检测 linger，不满足时给出 `loginctl enable-linger` 的建议 | M2 不启用 linger（§5.2）；设置页的说明写清楚“登出后本地 Daemon 会停” |
| **launchd 不轮转日志，Windows 任务计划不收集输出** | magpie 自己指定日志文件 | 已在 M1 的 `--log-file`；§5.2 的服务参数带上它 |

## 3. 卸载与升级（W4、W10、W11）

| 规则 | magpie 的教训 | birdie 里落在哪 |
| --- | --- | --- |
| **卸载先还原 Agent，再删自己的文件** | 用户手动删了 magpie 的目录，Codex 的 `openai_base_url` 还指着已经不存在的网关，每一轮都 502 | §5.6 的顺序和 `--uninstall-cleanup` |
| **一个用户撤销不了的改动，打 tag 前要真实跑一遍** | 更新器只跑了挑选的测试包就发布，坏了只能靠用户手动重装 | W11：自动更新必须用两个预发布版真实走一遍（`rc.1` → `rc.2`） |
| **后发布的旧版本会抢走 Latest** | 一个在更新版本之后发布的旧版本成了 Latest，已装的应用被“更新”回去 | §8：只发 prerelease，验证后手动转正；发版 workflow 不自动设 Latest |
| **新的下载源或固定的哈希，要对照厂商核实，并且只信任到“谁能写它”为止** | 钉住的 SHA-256 来自和二进制同一个分支，挡不住那个分支被改 | 安装包里的 `birdied` 和桌面端一起签名、一起由更新签名覆盖；升级本地 Daemon 时比的是安装包内的那份（§5.5），不从网络下载 |

## 4. 界面与测试（W1、W5、W6、W9）

| 规则 | magpie 的教训 | birdie 里落在哪 |
| --- | --- | --- |
| **用户看到的每个字都经过翻译函数，测试在中英文两种语言下都跑**（code standards） | GUI 测试只跑一种语言时，另一种语言下的布局问题和缺失的文案没人发现 | §2 的文案（i18n）一行；W1 起页面测试按中、英各跑一遍，加伪语言 `en-XA` 看截断 |
| **测试引擎不等于真实窗口** | Playwright 的 WebKit 通过了，真实的 WebKitGTK 在过渡动画里崩溃 | `ui.Tester` 通过不代表真实窗口没问题：§9 的 macOS 冒烟、W12 的实机检查不能省 |
| **一个按 OS 不同的路径，用每个 OS 的值测试；沙箱给出代码读的每个变量** | 测试的沙箱设了 `HOME`、`XDG_CONFIG_HOME`，没设 `XDG_DATA_HOME`，Linux 上红 | §4.3 的目录测试三个平台都跑；Agent 测试的沙箱覆盖各 Agent 读的全部目录变量（迁移清单的 `agentenv`） |
| **比较两个路径时两边都解析符号链接** | macOS 的 `/var` 是 `/private/var` 的链接，一边解析了一边没解析 | §7.2 的路径检查；测试在 macOS（临时目录是链接）上跑 |
| **测试里的路径按文件自己的编码比较** | JSON 里的 Windows 路径反斜杠是双写的，只在 Windows 上红 | W8 的 fixture 断言用解析后的值比较，不比较 JSON 原文 |
| **给测试换 HOME 的辅助函数，也要停掉之前在旧 HOME 下启动的东西** | 一个测试启动的插件宿主活到了后面的测试，后面的写入落进了前一个测试的 HOME | `test/desktop` 启动的 `birdied` 用 `t.Cleanup` 停掉并等它退出；W4 装的测试服务在测试结束时卸载 |
| **弄坏共享文件的测试，按原来的字节放回去，并检查放回成功** | 清理函数经被测代码写回，被测代码拒绝覆盖解析不了的文件，清理静默失败 | 每个测试一个独立的 HOME，不共享 Agent 配置 |

## 5. 给 M2 的具体待办

从上面推出来、计划里还没写明的几条，开工到对应工作包时落实：

1. **W4**：macOS 的 plist 用 `ProcessType` = `Standard`；服务定义带版本标记，旧版本的定义在启动探测时重写。（已完成：见 [../subsystems/daemonctl.md](../subsystems/daemonctl.md)；重写在桌面端启动时由 `app` 调用。）
2. **W4**：`systemctl --user` 不可用时区分“没有 systemd”“WSL 没开 systemd”“会话没有用户总线”三种原因。（已完成：`Systemd.Check` 返回带 `Kind` 的 `ErrUnsupported`。）
3. **W2**：`pkg/edit` 解析失败时原文件不动；BOM、CRLF 的读写往返测试。（已完成：随 magpie 的测试一起移植，见 [../subsystems/edit.md](../subsystems/edit.md)。）
4. **W8**：每个 Agent 一条“用户自己加的键在接入、同步、断开后都还在”的测试。（已完成：`internal/desktop/agents` 的 `TestAgents`。）
5. **W1**：页面测试在中文、英文下各跑一遍。（已完成：`internal/desktop/pages` 的测试按中、英文各渲染一遍，另用 `en-XA` 检查每一页的文字都经过文案函数。）
6. **W11**：发版 workflow 不自动设 Latest（只发 prerelease，手动转正）。
