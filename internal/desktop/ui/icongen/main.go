// icongen 画出 resources/icon.png（正式版）和 resources/icon-dev.png（mygo dev 的应用），1024×1024。
// 图形在 internal/desktop/ui/icon.go；改了它之后在仓库根目录运行：
//
//	go run ./internal/desktop/ui/icongen
package main

import (
	"image/png"
	"log"
	"os"

	"github.com/jorben/birdie/internal/desktop/ui"
)

func main() {
	for name, dev := range map[string]bool{"resources/icon.png": false, "resources/icon-dev.png": true} {
		f, err := os.Create(name)
		if err != nil {
			log.Fatal(err)
		}
		if err := png.Encode(f, ui.AppIcon(1024, dev)); err != nil {
			log.Fatal(err)
		}
		if err := f.Close(); err != nil {
			log.Fatal(err)
		}
	}
}
