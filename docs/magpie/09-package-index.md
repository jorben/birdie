# 09 · internal 包索引

> 行数 = 非测试 `.go` 文件的总行数（快照 `d953890`）。每个包在 birdie 里是移植、参考改造还是舍弃，见 [10-migration-notes.md](10-migration-notes.md)（按架构 v11 重新评审）。初版这里有一列“建议”，已删除，避免与新清单矛盾。

## 网关与路由

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `gateway` | 173,580 | 本地 LLM 端点：多协议、IR 转换、路由、回退、MCP、管理 API |
| `routes` | 1,286 | 路由策略扩展点（`Strategy`、`Seat`） |
| `gwmw` | 327 | 中间件扩展点（Agent 中间件、Masker） |
| `gwtool` | 72 | 工具扩展点 |
| `gwbudget` | 131 | 预算扩展点 |
| `middleware` | 1,707 | moejs 运行 JS 网关中间件 |
| `jsmod` | 56 | 把插件 JS 编译给 moejs 用 |
| `access` | 3,902 | 网关签发的命名 API key（含 MCP 权限） |
| `budget` | 1,023 | 网关 key 的 token / 花费限额 |
| `oidc` | 639 | OIDC token 换短期 key |
| `mtls` | 461 | 自建 CA 与 mTLS |
| `handoff` | 460 | 更新时交接监听 socket |
| `netproxy` | 4,544 | 决定对外请求走哪个代理 |
| `netguard` | 124 | 下载外部 URL 时的地址安全规则（防 SSRF） |
| `egress` | 531 | 检测出口地区 |
| `sigv4` | 133 | AWS SigV4 签名 |
| `stall` | 66 | 下载停滞检测 |
| `upstream` | 290 | 读厂商状态页 |
| `awake` | 313 | 请求进行中阻止系统休眠 |
| `beat` | 21 | 让周期任务对齐到同一时刻唤醒 |

## Provider、模型与账号

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `provider` | 127,445 | provider、账号、插件账号、路由组、额度、预设、远程 magpie |
| `catalog` | 6,862 | models.dev 模型目录加内置兜底 |
| `codexcat` | 1,651 | 按 Codex 格式生成模型目录 |
| `plugin` | 15,762 | Bun 宿主跑 OpenCode 插件 |
| `pluginrt` | 1,028 | 内置插件运行时 |
| `qoder` | 81 | Qoder 账号迁移残留 |
| `claudecode` | 590 | 查找或下载 Claude Code 二进制 |
| `claudetui` | 3,322 | 在 PTY 里驱动 Claude Code 交互模式 |
| `claudeseal` | 47 | Claude 签名推理在 Responses 里往返 |
| `claudelock` | 100 | 兼容 Claude Code 的 mkdir 锁 |
| `codexrelay` | 357 | magpie 退出时保持 Codex 线程可用 |
| `codexsummary` | 66 | Codex 压缩项 |
| `bridgesid` | 184 | 标识订阅桥产生的会话 |
| `ghtoken` | 223 | 请求 GitHub API 时带用户 token |
| `probelog` | 237 | 记录 magpie 自发的探测请求 |
| `fx` | 244 | 美元兑人民币汇率 |
| `dayzone` | 146 | 自定义“一天”从几点开始 |
| `iconproxy` | 28 | 远程图标经代理下载 |
| `source` | 344 | 官方源加镜像回退 |

## Agent 接入

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `agent` | 83,437 | 约 95 个 Agent 的配置描述、连接、漂移、断开 |
| `edit` | 4,933 | 保留格式的 JSON/JSONC/TOML/YAML 编辑 |
| `agentplug` | 930 | 插件声明的 Agent（moejs） |
| `agentenv` | 214 | Agent 相关环境变量清单（测试沙箱用） |
| `desktopdir` | 331 | Claude Desktop 目录定位 |
| `desktopiso` | 344 | 用独立目录启动 Claude Desktop |
| `wslrun` | 682 | 在 WSL distro 中运行命令 |
| `profile` | 641 | 方案：所有 Agent 设置的命名快照 |
| `tune` | 573 | 用历史回放推荐压缩和缓存参数 |
| `uninstall` | 576 | 卸载时先还原 Agent |

## 资料库、MCP、记忆

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `library` | 63,593 | 指令、MCP、技能、hooks 等下发到各 Agent |
| `mcpauth` | 2,251 | 远程 MCP 的 OAuth 统一登录 |
| `coderun` | 886 | MCP 路由 code mode 的沙箱进程 |
| `memory` | 3,622 | 跨 Agent 共享记忆 |
| `memdistill` | 1,124 | 从对话中提取记忆 |
| `memembed` | 671 | 本地向量模型做语义检索 |
| `claudemem` | 609 | 导入 claude-mem |
| `artifact` | 4,600 | Agent 生成页面的存储与托管 |
| `fasttools` | 2,203 | 给 Antigravity 用的批量工具 MCP |
| `imagemcp` | 1,322 | 生图 / 生视频 MCP（stdio） |
| `browsermcp` | 363 | 浏览器 MCP 的 stdio 转发 |
| `browserext` | 173 | Magpie Browser 浏览器扩展 |
| `settingsmcp` | 594 | 设置 MCP |
| `libshare` | 735 | 分享规则和指令到 usemagpie.ai |
| `groupshare` | 721 | 分享路由组到 usemagpie.ai |

## 隐私、用量、会话

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `redact` | 8,953 | 规则脱敏与还原（占位符） |
| `pii` | 8,442 | 本地 PII 模型 |
| `masking` | 712 | 把脱敏接到网关的 Masker |
| `maskrec` | 1,180 | 脱敏记录（不含原值） |
| `usage` | 20,782 | 用量账本、Observer 扩展点 |
| `usageapi` | 1,231 | 用量汇总 API |
| `otlp` | 1,112 | OTLP 导出 |
| `sessions` | 46,715 | 解析各 Agent 的会话文件 |
| `stats` | 459 | 匿名使用统计（PostHog） |
| `bark`、`chatpush` | 555 | 额度提醒推送 |

## 界面与入口

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `cli` | 28,116 | 所有子命令 |
| `gui` | 50,912 | Wails 桌面加 Web UI 和 `/api/*` |
| `tui` | 6,001 | bubbletea 终端 UI |
| `settings` | 5,154 | `settings.json` |
| `settingsapi` | 536 | 设置保存的统一入口（GUI 和 CLI 共用） |
| `uilang` | 102 | 界面语言 |
| `applog` | 761 | 桌面 App 日志落盘 |
| `tuidrive`、`tuihelper`、`tuitools` | 2,025 | 在 PTY 里驱动 Agent TUI，桥接工具 |
| `omarchy`、`fonts`、`shortcut`、`webview2env`、`rosetta`、`winarm`、`conptypair`、`h264` | — | 平台和桌面细节 |
| `ccswitchlink` | 460 | 兼容旧版 ccswitch:// 链接 |
| `notices` | 8 | 第三方许可声明 |

## 运维与基础设施

| 包 | 行数 | 说明 |
| --- | ---: | --- |
| `appdir` | 2,684 | 配置和缓存目录、便携模式 |
| `filelock` | 139 | 跨进程文件锁 |
| `lastgood` | 333 | 保留上一份好的状态文件 |
| `steady` | 236 | Windows 上 rename 竞态的处理 |
| `filememo` | 491 | 按文件变化缓存解析结果 |
| `proc` | 5,737 | 统一创建子进程（Windows 不弹窗） |
| `lazyre` | 124 | 延迟编译的正则 |
| `capre` | 30 | 限长正则 |
| `dirent` | 984 | 目录项判断（含链接） |
| `sqlitedb` | 45 | 统一的 SQLite 引入（修 libc getenv 问题） |
| `libc` | 31 | 判断 glibc 还是 musl |
| `gitaddr` | 62 | git 地址去掉 token |
| `testenv` | 999 | 测试隔离 HOME 等目录 |
| `update` | 7,422 | 自更新 |
| `daemon` | 891 | systemd / launchd 服务 |
| `autostart` | 1,000 | 登录后自动启动 |
| `backup` | 1,928 | 加密备份 |
| `davsync` | 7,186 | WebDAV / S3 / GitHub 同步 |
| `signinpage` | 63 | 登录回调落地页 |
