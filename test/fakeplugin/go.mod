module github.com/jorben/birdie/test/fakeplugin

go 1.27.3

require (
	github.com/jorben/birdie v0.0.0
	github.com/jorben/birdie/pkg/plugin v0.1.0
)

// 主 module 没有 v0.0.0 这个版本：go.work 里由工作区解析，但完整的模块图（引入第三方依赖后
// go 需要它）仍会去读这个版本的 go.mod，所以只对 v0.0.0 replace 到本地
replace github.com/jorben/birdie v0.0.0 => ../..
