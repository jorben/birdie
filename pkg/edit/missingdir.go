package edit

// MissingDir 在写入前、文件所在的目录不存在时调用；返回错误时不建目录、不写入，错误原样返回给调用方。
//
// 这是 magpie 的 appdir.Gone 在 birdie 里的形式（docs/magpie/10-migration-notes.md §4：路径相关的判断
// 由调用方给出）：Agent 的配置目录由它自己的变量指定（CLAUDE_CONFIG_DIR、CODEX_HOME 等），而那个目录
// 连同上一级都已经不在时，Agent 不会再读它，建回来只会留下一个没人读的目录。哪些变量算数由
// internal/desktop/localhost 决定，它在启动时设置这个钩子。nil 时照常新建目录。
//
// 只在程序启动时设置一次，之后不要再改：写入可以在任何 goroutine 上发生。
var MissingDir func(dir string) error
