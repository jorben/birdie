// Package outbound 是 birdied 发往上游（厂商、models.dev）的 HTTP 客户端。
//
// 出站代理只认环境变量和 provider 的 proxy 设置，不探测系统代理（D13）：
//
//   - ""：跟随环境变量 HTTPS_PROXY / HTTP_PROXY / NO_PROXY；这两个都没设时读 ALL_PROXY
//     （Go 标准库不读它，magpie netproxy 补了这一条）；
//   - "direct"：不走任何代理；
//   - 一个代理地址：http://、https:// 或 socks5://。
package outbound

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/buildinfo"
)

// Direct 是 provider proxy 的取值：不走任何代理。
const Direct = "direct"

// ParseProxy 检查 provider 的 proxy 设置。
func ParseProxy(s string) (*url.URL, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == Direct {
		return nil, nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("proxy %q: want http://, https:// or socks5://host:port, or %q", Redact(s), Direct)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("proxy %q: unsupported scheme %q", Redact(s), u.Scheme)
	}
	return u, nil
}

// Redact 把代理地址里的密码换成 ***，用于响应和日志。
func Redact(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	if _, has := u.User.Password(); has {
		u.User = url.UserPassword(u.User.Username(), "***")
	}
	return strings.Replace(u.String(), "%2A%2A%2A", "***", 1)
}

var (
	mu      sync.Mutex
	clients = map[string]*http.Client{}
)

// Client 返回按 proxy 设置出站的 http.Client（同一设置共用一个，复用连接）。
// 不设总超时：流式回复可能很长，调用方用 context 控制。
func Client(proxy string) (*http.Client, error) {
	proxy = strings.TrimSpace(proxy)
	mu.Lock()
	defer mu.Unlock()
	if c, ok := clients[proxy]; ok {
		return c, nil
	}
	u, err := ParseProxy(proxy)
	if err != nil {
		return nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ResponseHeaderTimeout = 0
	tr.TLSHandshakeTimeout = 15 * time.Second
	tr.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	tr.ForceAttemptHTTP2 = true
	// HTTP/2 连接 15 秒没有任何帧时发 ping，再 15 秒没有回应就关掉：断了却没收到 FIN 的连接
	// 不会让流式请求一直挂着（docs/m1/01-plan.md §7.4 G4）
	tr.HTTP2 = &http.HTTP2Config{SendPingTimeout: 15 * time.Second, PingTimeout: 15 * time.Second}
	switch {
	case proxy == Direct:
		tr.Proxy = nil
	case u != nil:
		tr.Proxy = http.ProxyURL(u)
	default:
		tr.Proxy = FromEnvironment
	}
	c := &http.Client{Transport: &uaTransport{base: tr}}
	clients[proxy] = c
	return c, nil
}

// FromEnvironment 是 http.ProxyFromEnvironment，加上 ALL_PROXY：HTTPS_PROXY 和 HTTP_PROXY
// 都没设时用它（仍然遵守 NO_PROXY）。
func FromEnvironment(req *http.Request) (*url.URL, error) {
	if getenv("HTTPS_PROXY", "https_proxy") != "" || getenv("HTTP_PROXY", "http_proxy") != "" {
		return http.ProxyFromEnvironment(req)
	}
	all := getenv("ALL_PROXY", "all_proxy")
	if all == "" {
		return nil, nil
	}
	if noProxy(req.URL.Hostname(), getenv("NO_PROXY", "no_proxy")) {
		return nil, nil
	}
	u, err := url.Parse(all)
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid ALL_PROXY")
	}
	return u, nil
}

func getenv(keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// noProxy 按 NO_PROXY 的常见写法匹配：逗号分隔，"*" 表示全部，域名按后缀匹配
// （".example.com" 和 "example.com" 都匹配子域名），IP 和 CIDR 精确匹配。
func noProxy(host, list string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	ip := net.ParseIP(host)
	for _, e := range strings.Split(list, ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if e == "*" {
			return true
		}
		if h, _, err := net.SplitHostPort(e); err == nil {
			e = h
		}
		if _, cidr, err := net.ParseCIDR(e); err == nil {
			if ip != nil && cidr.Contains(ip) {
				return true
			}
			continue
		}
		e = strings.TrimPrefix(e, "*")
		e = strings.TrimPrefix(e, ".")
		if host == e || strings.HasSuffix(host, "."+e) {
			return true
		}
	}
	return false
}

// userAgent 是发给上游的 User-Agent：birdie/<版本>。不设的话是 Go 默认的 Go-http-client/1.1，
// 厂商那边分不出是谁。
var userAgent = sync.OnceValue(func() string { return "birdie/" + buildinfo.Read().Version })

// UserAgent 是 birdied 出站请求的 User-Agent。
func UserAgent() string { return userAgent() }

// uaTransport 给没有 User-Agent 的请求补上 birdie 的：已经设了的（插件按厂商的要求设的）不动。
type uaTransport struct{ base *http.Transport }

func (t *uaTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("User-Agent") == "" {
		req = req.Clone(req.Context()) // RoundTripper 不能改调用方的请求
		req.Header.Set("User-Agent", userAgent())
	}
	return t.base.RoundTrip(req)
}

// Transport 返回 c 底层的 *http.Transport（测试用）。
func Transport(c *http.Client) *http.Transport {
	if u, ok := c.Transport.(*uaTransport); ok {
		return u.base
	}
	t, _ := c.Transport.(*http.Transport)
	return t
}
