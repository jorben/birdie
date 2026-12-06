# 子系统：数据目录与状态文件

> 代码：`internal/daemon/store`、`internal/x/atomicfile`，以及移植自 magpie 的 `internal/x/{steady,lastgood,filelock}`。依据：[M1 计划](../m1/01-plan.md) §4。

## 职责

- 打开数据目录：创建（0700，已存在且权限更宽时收紧），拿 `daemon.lock`。锁用操作系统的文件锁（flock / LockFileEx），拿不到立即返回 `store.ErrLocked`，不等待。
- `instance.json`：第一次启动时生成 `instanceId`（`inst_` + 16 位随机），之后不变。读不出时报错，不重新生成。
- `secret.key`：32 字节，0600，第一次启动时生成；长度不对时报错、拒绝启动（重新生成会让已有密文全部解不开）。`store.Sealer` 用它做 AES-256-GCM，密文形如 `enc:v1:<base64>`。
- `runtime.json`：每次启动写入实际监听地址、pid、版本；正常退出时删除，异常退出留下的下次覆盖。
- 带版本的 JSON：`store.ReadJSON` / `WriteJSON`。顶层必须有 `"version": 1`；版本更高时返回 `*store.VersionError`（提示升级 birdied）。

## 写入与读取（`atomicfile`）

所有状态文件都经 `atomicfile`，不在各个包里各写一套：

| | 做法 |
| --- | --- |
| 写 | 临时文件 → fsync → rename（`steady.WriteFile`，Windows 上等过 rename 竞态）；写入的内容本身必须有效，否则拒绝写 |
| 读 | 文件不存在才是 `fs.ErrNotExist`；存在但无效时回退到 `.bak`；都不行返回 `atomicfile.ErrUnreadable`，**绝不当作空** |
| `.bak`：Generational | 写之前把当前文件留作 `.bak`（上一代）。普通状态文件用它 |
| `.bak`：Mirror | 先写 `.bak` 再写文件，两者始终是同一代，`.bak` 永远不比文件旧。`keys.json`、`admin-headers` 用它：回退到上一代会让刚吊销的凭证重新生效 |

Mirror 先写 `.bak`：如果 `.bak` 写成功而文件写失败，调用方收到错误、内存状态不变，`.bak` 比文件新一代；之后文件损坏时回退到的是“没提交的那一次写”，对凭证来说只会多一个从没交出去的 key，或者多吊销一个已经报告失败的 key，不会让吊销失效。

## 依赖

只用标准库。`filelock` 的 Windows 实现直接从 kernel32 调 `LockFileEx`，没有引入 `golang.org/x/sys`。

## 测试

- “读失败不当作空”：全零文件、半个 JSON，没有 `.bak` 时 `ErrUnreadable`。
- Mirror 不会让吊销复活：`internal/daemon/auth` 的 `TestCorruptKeysFallBackWithoutResurrecting`，把 keys.json 改成 Generational 时这个测试失败（实现时手动验证过）。
- `steady` 的 Windows 测试只在 Windows 上编译，CI 在 Windows 上真的跑。
