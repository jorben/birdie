# 子系统：保格式编辑（`pkg/edit`）与 `filememo`

> 代码：`pkg/edit`、`internal/x/filememo`，移植自 magpie `internal/edit`、`internal/filememo`（快照 `6dbd6e5`）。依据：[M2 计划](../m2/01-plan.md) §7.1、§9，W2；[迁移清单](../magpie/10-migration-notes.md) §2、§4.1。

Agent 接入（W7、W8）改用户的配置文件时只动 birdie 写的键：注释、顺序、缩进、BOM、换行符原样保留。机制和 magpie 一样，代码基本原样移植（注释仍是 magpie 的英文），改动只有下面几处。

## 支持的格式和入口

| 格式 | 读 | 写 / 删 |
| --- | --- | --- |
| JSON、JSONC（注释、尾逗号） | `GetJSON`、`GetJSONRaw`、`GetJSONItem` | `SetJSON`、`DelJSON`、`PatchJSON`（内存里的字节）、`SetJSONItem`、`DelJSONItem`（数组里按字段匹配的一项） |
| TOML | `GetTOMLTop`、`GetTOMLTable`、`TOMLTables`、`EachTOMLTable` | `SetTOMLTop`、`SetTOMLTable`、`SetTOMLKey`、`DelTOMLTable`、`SetTOMLArrayTable(s)`、`SetTOMLTables` |
| YAML | `GetYAMLTop`、`GetYAML`、`GetYAMLMap`、`GetYAMLList` | `SetYAMLTop`、`SetYAML`、`DelYAML`、`EditYAMLNode` |
| env（`KEY=value`） | `GetEnvFile` | `SetEnvFile`、`DelEnvFile` |

公共的部分：`Read`（去掉 BOM）、`WriteAtomic`（同目录临时文件加 rename；有硬链接时原地写，链接不断；写回时恢复 BOM）、`Atomically`（多个文件一起写，失败时都回到原样）、`Target`、`IsLink`（配置文件是符号链接时改链接指向的文件）。

## 和 magpie 不同的地方

- **`appdir.Gone` 换成钩子 `MissingDir`**：magpie 在写入前检查“这个目录是 Agent 的变量指定的、而且已经连同上一级一起不在了”，是就拒绝写入，免得建回一个 Agent 不再读的目录。birdie 的 `pkg/edit` 不知道 Agent 的变量（那是 `internal/desktop/localhost` 的事，迁移清单 §6 的“路径由调用方传入”），所以改成包级的钩子 `edit.MissingDir func(dir string) error`：文件所在的目录不存在时调用，返回错误就不建目录、不写入。`localhost` 在启动时设置（W7）；没设置时照常新建。
- **YAML 用上游的 `gopkg.in/yaml.v3` v3.0.1**：magpie 用的是打过内存补丁的副本（`third_party/yaml.v3`），补丁只影响内存占用，不影响行为。
- 包注释、导入路径、测试里的 `TestMain` 改用 birdie 的 `internal/x/testenv`（测试在临时 HOME 里跑，碰不到真实的配置）。

## 依赖

`gopkg.in/yaml.v3`、`github.com/pelletier/go-toml/v2`、`github.com/tidwall/{gjson,jsonc,match,pretty}`，`filememo` 用 `github.com/fsnotify/fsnotify`（Windows 上经 `golang.org/x/sys`）。版本和 magpie 快照相同。都登记在 `internal/deptest` 的 `thirdParty` 和 `editModules`（`pkg/edit` 只能依赖标准库、`internal/x` 和这些），`THIRD_PARTY_NOTICES` 附许可证。它们只链接进桌面端；`birdied` 的依赖里一个都没有（deptest 和 CI 的 `go version -m` 检查）。

## `filememo`

按文件的变化缓存读到的内容（`os.Stat` 的大小和修改时间，加 fsnotify 的事件），同一个配置文件在一帧里被多个字段读时不重复读盘、不重复解析。Daemon 用不到它（D34）。

## 测试

移植了 magpie 的全部测试（`pkg/edit` 和 `internal/x/filememo` 共 620 个），三个平台的 CI 都跑。和 M2 计划、[02-lessons.md](../m2/02-lessons.md) §1 对得上的几组：

| 要求 | 测试 |
| --- | --- |
| 解析失败时原文件不动，报错 | `TestJSONEditsPreserveInvalidFiles`、`TestJSONItemEditsPreserveInvalidFiles`、`TestTOMLTableParseErrorLeavesFileUntouched`、`yaml_validation_test.go` |
| BOM 读时去掉、写时保留 | `bom_test.go`（JSON、JSON 数组、TOML、env、YAML） |
| CRLF 保留 | `crlf_test.go`、`crlf_json_test.go`、`crlf_yaml_test.go`、`crlf_review_test.go` |
| 注释、尾逗号 | `jsonc_comments_test.go`、`jsonc_trailing_comma_test.go`、`jsonarray_comment_test.go`、`env_comment_test.go` |
| 符号链接、硬链接 | `symlink_test.go`、`hardlink_test.go` |
| 没变化时不写 | `unchanged_test.go` |
| 写到一半失败（磁盘满、flush 失败）不留半个文件 | `sync_1505_test.go` |
| 不建回 Agent 已经不用的目录 | `gone_test.go`（改为通过 `MissingDir`） |

故意改坏：让 `keepBOM` 不再恢复 BOM，`bom_test.go` 的四个测试失败。
