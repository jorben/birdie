// Package plugin 是 birdie 订阅插件唯一可以依赖的接口模块。
//
// 它是独立的 Go module（github.com/jorben/birdie/pkg/plugin），不依赖主仓库的任何包，
// 单独打 tag。v0 阶段不承诺兼容，接口在 M1 的 W10 定义，见 docs/architecture.md §2.4。
package plugin
