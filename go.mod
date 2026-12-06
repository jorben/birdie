module github.com/jorben/birdie

go 1.27.3

require (
	github.com/egoist/mygo v0.11.1
	github.com/fsnotify/fsnotify v1.9.0
	// 开发时由 go.work 解析到 ./pkg/plugin；脱离 go.work 时用这个 tag。pkg/plugin 改了接口时，
	// 先打它的新 tag，再改这里（docs/m1/01-plan.md §9.4）
	github.com/jorben/birdie/pkg/plugin v0.1.0
	github.com/oneo-me/onevra/source v0.2026.19
	github.com/pelletier/go-toml/v2 v2.2.4
	github.com/tidwall/gjson v1.19.0
	github.com/tidwall/jsonc v0.3.3
	golang.org/x/image v0.48.0
	golang.org/x/sys v0.50.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/ebitengine/purego v0.11.3 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/klauspost/compress v1.18.6 // indirect
	github.com/tidwall/match v1.1.1 // indirect
	github.com/tidwall/pretty v1.2.0 // indirect
	github.com/ulikunitz/xz v0.5.15 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

tool github.com/egoist/mygo/cmd/mygo
