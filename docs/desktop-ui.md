# 桌面端 UI 选型：MyGo + Onevra / Lobe MyGo

> 调研日期：2026-12-04。数据来自三个仓库的 GitHub API、源码和文档站。
> 已定：桌面壳用 [MyGo](https://github.com/egoist/mygo)（`egoist/mygo`），界面用它的原生 UI（`package ui`，GPU 绘制，无 WebView、无 JS）。
> 本文比较两个基于 MyGo 的组件库：[Onevra](https://oneo-me.github.io/onevra/docs/components)（`oneo-me/onevra`）和 [Lobe MyGo](https://mygo.lobehub.com/getting-started)（`lobehub/lobe-mygo`）。

## 1. 结论

**已定：Onevra**（2026-12-04，见 [architecture.md](architecture.md) D5）。

选型理由： birdie 桌面端本质上是一个管理控制台，需要表格、图表、树、设置页、侧边栏布局。Onevra 都现成提供，Lobe MyGo 没有表格、图表和树。Onevra 的维护节奏（定期发版、测试多）也明显好于 Lobe MyGo（打不到 tag，11-16 之后没有提交）。
Lobe MyGo 的优势是 Lobe UI 的视觉风格，以及表单、分页、可拖拽排序列表这些组件。不过前两项 Onevra 可以用 Settings 和虚拟化 Table 替代，拖拽排序 Onevra 的 List 也支持。

两个库都只有一个主要维护者，API 也都还不稳定，所以无论选哪个，都建议在 birdie 内包一层 `desktop/ui`（见 §5）。

## 2. 基本情况

| | MyGo（底座） | Onevra | Lobe MyGo |
| --- | --- | --- | --- |
| 仓库 | `egoist/mygo` | `oneo-me/onevra`（模块 `github.com/oneo-me/onevra/source`） | `lobehub/lobe-mygo` |
| 创建时间 | 2026-09-26 | 2026-10-06 | 2026-11-08 |
| Star / Fork | 7,462 / 492 | 344 / 15 | 279 / 12 |
| 最近提交 | 2026-12-03（最近 100 个提交只用了 3 天） | 2026-11-25 | 2026-11-16 |
| 发版 | v0.11.1（12-02），约每周一个 minor | `source/v0.2026.19`（11-25），共 19 个 tag | **没有 tag**，只有伪版本 |
| 贡献者 | egoist 1,046 次，另有多位活跃贡献者 | oneo-me 391 次，其余 6 次 | Innei 30 次，其余 3 次 |
| 依赖的 MyGo | — | v0.10.0 | v0.8.4 的伪版本（11-08） |
| Go 版本要求 | 1.27.3 | 1.27.3 | 1.27.3 |
| 代码量（非测试 / 测试文件） | 45.9 万行，1,375 / 1,094 | 7.3 万行，348 / 181 | 3.0 万行，341 / 108 |
| 许可证 | MIT | MIT | MIT |
| 稳定性声明 | 0.x，迭代很快 | “experimental，public API is not stable” | `TODO.md` 列了大量和 Lobe UI 的差距，包括多个 P1 |

## 3. 组件覆盖（按 birdie 需要的功能）

MyGo 自己的 `ui` 包已经有基础控件（table、chart、tree、sidebar、form、toast、menu、split……），但样式比较朴素。两个库都是在它上面重新设计样式，再补上缺的组件。

| birdie 需要 | 用在哪里 | Onevra | Lobe MyGo |
| --- | --- | --- | --- |
| 侧边栏 + 内容区的窗口外壳 | 主窗口 | ✅ `shells/sidebar`、`shells/plain`（隐藏标题栏，Windows 自绘标题栏按钮） | ✅ `layout`、`SideNav`、`DraggableSideNav` |
| 表格（大数据量） | provider 列表、key、用量明细、路由历史 | ✅ `Table`（带虚拟化）、`GridView` | ❌ 只有 `List` |
| 图表 | 用量 / 花费趋势、额度 | ✅ `chart`、`Treemap` | ❌ |
| 关系图 / 流程图 | 路由组结构、Agent → 网关 → provider 链路 | ✅ `graph`、`flow` | ❌ |
| 树 | 嵌套路由组 | ✅ `Tree`（带虚拟化） | ❌ |
| 设置页 | 设置项很多，需要搜索 | ✅ `Settings`：可搜索，由定义生成分类、分组和行 | ⚠️ 用 `form` 自己搭 |
| 表单 | provider 编辑器 | ⚠️ 用 TextBox、Select 等控件组合 | ✅ `form`（group、footer） |
| 下拉选择（带搜索） | 选模型 | ✅ `Select`（可搜索） | ✅ `Select`、`AutoComplete`、`SearchBar` |
| 标签输入 | 模型白名单、header 列表 | ✅ `TagInput` | ⚠️ 只有 `Tag` 展示 |
| 拖拽排序 | 路由组成员顺序 | ✅ `List` 支持重排 | ✅ `SortableList` |
| 对话框 / 抽屉 | 编辑器 | ✅ `Dialog` | ✅ `Modal`、`Drawer`、`FloatingSheet` |
| 提示 | 操作反馈 | ✅ `Toast`、`Badge`、`Progress`、`Skeleton` | ✅ `Toast`、`Alert`、`Result`、`Spin` |
| 分页 | 用量明细 | ⚠️ 用虚拟化表格滚动代替 | ✅ `Pagination` |
| 代码 / JSON 展示 | 请求体、配置预览 | ✅ 代码高亮、Markdown | ✅ `Highlighter`、`Snippet`、`Markdown`（支持流式） |
| 命令面板 | 快速跳转 | ✅ `command` | ❌ |
| 分割面板 | 列表 + 详情 | ✅ `Split` | ⚠️ `DraggablePanel` |
| 托盘、钥匙串、单实例、深链、自动更新、打包 | 桌面集成 | 由 MyGo 提供，与组件库无关；Onevra 附带托盘、菜单栏应用、启动器等示例 | 同左 |
| 多语言 | 中英文 | 应用自己提供文案（库内有本地化支持） | 内置 `en`、`zh-Hans` 文案 |

Onevra 缺的（表单容器、分页）都能用现有控件拼出来。Lobe MyGo 缺的（表格、图表、树）却是 birdie 的核心页面要用的，只能回退到 MyGo 原生样式的组件，界面风格会不统一。

## 4. 兼容性验证

本机实测（Go 1.27.3 工具链，darwin/arm64），只编译库代码，没有编译示例：

| 检查 | Onevra | Lobe MyGo |
| --- | --- | --- |
| 用仓库锁定的 MyGo 版本 `go build` | ✅（`./components/... ./shells/... ./theme/...`） | ✅（`./pkg/...`） |
| 升级到 MyGo v0.11.1 后 `go build` | ✅ | ✅ |

没有做的：运行两个库自带的测试、实际打开窗口看渲染效果、在 Windows 和 Linux 上验证。Onevra 自己的文档也说明，Windows 和 Linux 需要单独做原生验证，不能只看能否编译。

## 5. 风险与对策

| 风险 | 对策 |
| --- | --- |
| MyGo 很新（两个多月），0.x 版本迭代很快 | 锁定 MyGo 版本，按固定节奏统一升级，不追最新 |
| 两个组件库都由一个人主导，API 不稳定 | birdie 内建 `desktop/ui` 包，页面只调用这一层；库 API 变化或停止维护时只改这一层。MIT 许可，必要时可以 fork |
| birdie 需要 Go 1.27.3 | Daemon 和桌面端放在同一个 Go module 里，统一使用 1.27.x |
| 跨平台表现未验证 | M2 里程碑安排 Windows 和 Linux 的实机检查 |

## 6. 技术验证原型（M1 的 W14）

已排进 M1，和 Daemon 的 W0–W3 并行做，见 [m1/01-plan.md](m1/01-plan.md) §11 的 W14。

用 Onevra 做一个约 200 行的原型：侧边栏外壳 + provider 表格 + 用量图表 + 设置页，先接假数据，W3 完成后接上真实的管理 API。在 macOS、Windows、Linux 上各跑一遍，确认渲染、中文输入法和高 DPI 表现；同时验证 MyGo 提供的钥匙串读写、托盘，以及用户级服务（launchd、systemd `--user`、Windows 任务计划）的安装和启动。有不通过的项时，在 M2 开工前重新评估 D5。

**结果（2026-12-06）**：D5 保留，M2 可以开工；详细结论和需要人工补的检查见 [m1/02-desktop-spike.md](m1/02-desktop-spike.md)。
