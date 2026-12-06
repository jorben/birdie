module github.com/jorben/birdie

go 1.27.3

// 开发时由 go.work 解析到 ./pkg/plugin；发版前先打 pkg/plugin 的 tag 再改成那个版本（docs/m1/01-plan.md §9.4）
require github.com/jorben/birdie/pkg/plugin v0.0.0
