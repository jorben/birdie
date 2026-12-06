// Command gen 生成模型目录的兜底快照 bundled.json.gz：从 models.dev（或本地的 api.json）
// 读目录，只留预设用到的几家，精简字段后压缩。在 internal/daemon/catalog 下执行 go generate。
package main

import (
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jorben/birdie/internal/daemon/catalog"
)

func main() {
	in := flag.String("in", catalog.DefaultURL, "models.dev api.json: a URL or a local file")
	out := flag.String("out", "bundled.json.gz", "output file")
	flag.Parse()
	raw, err := read(*in)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	d, err := catalog.Parse(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	d.FetchedAt = time.Now().UTC().Truncate(time.Second)
	b, err := d.Filter(catalog.BundledProviders).EncodeGzip()
	if err == nil {
		err = os.WriteFile(*out, b, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s: %d bytes\n", *out, len(b))
}

func read(src string) ([]byte, error) {
	if len(src) > 8 && (src[:7] == "http://" || src[:8] == "https://") {
		resp, err := http.Get(src)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: HTTP %d", src, resp.StatusCode)
		}
		return io.ReadAll(resp.Body)
	}
	return os.ReadFile(src)
}
