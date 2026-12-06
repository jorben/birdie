module github.com/jorben/birdie

go 1.27.3

require (
	github.com/egoist/mygo v0.11.1
	// 开发时由 go.work 解析到 ./pkg/plugin；脱离 go.work 时用这个 tag。pkg/plugin 改了接口时，
	// 先打它的新 tag，再改这里（docs/m1/01-plan.md §9.4）
	github.com/jorben/birdie/pkg/plugin v0.1.0
	github.com/oneo-me/onevra/source v0.2026.19
)

require (
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	golang.org/x/image v0.48.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)
