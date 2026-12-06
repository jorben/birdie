module github.com/jorben/birdie

go 1.27.3

// 开发时由 go.work 解析到 ./pkg/plugin；脱离 go.work 时用这个 tag。pkg/plugin 改了接口时，
// 先打它的新 tag，再改这里（docs/m1/01-plan.md §9.4）
require github.com/jorben/birdie/pkg/plugin v0.1.0
