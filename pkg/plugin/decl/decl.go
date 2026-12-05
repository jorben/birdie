// Package decl 放插件交给桌面端的界面声明类型：授权方式、设置项 schema、额度、进度、错误码。
//
// 它只放纯数据类型，pkg/api 直接引用，桌面端只能依赖它而不能依赖 pkg/plugin 本身
// （docs/architecture.md §2.6）。类型在 M1 的 W10 定义。
package decl
