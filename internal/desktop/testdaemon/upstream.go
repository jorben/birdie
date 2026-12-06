package testdaemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Upstream 是一个只有 Chat 协议的假厂商：GET 列出 models，POST 回一句 "hello world"（流式和非流式都行）。
func Upstream(t testing.TB, models ...string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			var items []string
			for _, m := range models {
				items = append(items, fmt.Sprintf(`{"id":%q}`, m))
			}
			io.WriteString(w, `{"data":[`+strings.Join(items, ",")+`]}`)
			return
		}
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		usage := `"usage":{"prompt_tokens":11,"completion_tokens":2}`
		if !req.Stream {
			io.WriteString(w, `{"id":"c","model":"`+req.Model+`","choices":[{"index":0,"message":{"role":"assistant","content":"hello world"},"finish_reason":"stop"}],`+usage+`}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", `{"id":"c","model":"`+req.Model+`","choices":[{"index":0,"delta":{"content":"hello world"},"finish_reason":"stop"}]}`)
		fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", `{"id":"c","choices":[],`+usage+`}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// AdminHeader 经控制 socket 给设备 name 生成一组管理 header（已有就 rotate），返回 header 名和值。
func (d *Daemon) AdminHeader(t testing.TB, name string) (string, string) {
	t.Helper()
	out, err := d.Run("admin-header", "add", name, "--json")
	if err != nil {
		out, err = d.Run("admin-header", "rotate", name, "--json")
	}
	if err != nil {
		t.Fatal(err)
	}
	var sec struct{ Header, Value string }
	if err := json.Unmarshal([]byte(out), &sec); err != nil {
		t.Fatal(err)
	}
	return sec.Header, sec.Value
}

// InferenceURL 是推理地址。
func (d *Daemon) InferenceURL() string { return "http://" + d.RT.Listen }
