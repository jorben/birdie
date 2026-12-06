// Package config 解析 birdied 的启动参数和环境变量（docs/m1/01-plan.md §4.1）。
// 优先级：命令行参数 > 环境变量 > 默认值。
package config

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 默认监听地址。端口特意不用 magpie 的 3425（architecture.md §2）。
const (
	DefaultListen      = "127.0.0.1:3525"
	DefaultAdminListen = "127.0.0.1:3526"
	// DefaultAdminHeader 是管理 header 默认的名字。
	DefaultAdminHeader = "X-Birdie-Admin-Key"
	// DefaultCatalogURL 是模型目录（models.dev）的地址；"off" 表示不联网更新。
	DefaultCatalogURL = "https://models.dev/api.json"
)

// Config 是 birdied 的全部启动配置。
type Config struct {
	Listen          string
	AdminListen     string
	DataDir         string
	CacheDir        string
	ControlSocket   string
	PublicURL       string
	CatalogURL      string
	AdminHeader     *Header // --admin-header / BIRDIE_ADMIN_HEADER；nil 表示没有
	TrustedPlugins  []TrustedPlugin
	LogLevel        slog.Level
	LogFile         string
	ShutdownTimeout time.Duration
	// FirstByteTimeout 是流式请求从收到到开始输出的上限（docs/m1/01-plan.md §7.6），0 表示不限
	FirstByteTimeout time.Duration

	adminHeader, logLevel string
	trustedErr            error
}

// Header 是一组 `Name: value`。
type Header struct {
	Name, Value string
}

// TrustedPlugin 是 BIRDIE_TRUSTED_PLUGINS 里的一项；Version 为 "*" 表示任意版本。
type TrustedPlugin struct {
	Module, Version string
}

// Getenv 是读环境变量的函数，测试里替换。
type Getenv func(string) string

func envOr(getenv Getenv, key, def string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return def
}

// BindServe 把 serve 用的全部参数注册到 fs，默认值取环境变量。
func (c *Config) BindServe(fs *flag.FlagSet, getenv Getenv) {
	fs.StringVar(&c.Listen, "listen", envOr(getenv, "BIRDIE_LISTEN", DefaultListen), "推理面监听地址")
	fs.StringVar(&c.AdminListen, "admin-listen", envOr(getenv, "BIRDIE_ADMIN_LISTEN", DefaultAdminListen), "管理面监听地址")
	c.BindClient(fs, getenv)
	fs.StringVar(&c.CacheDir, "cache-dir", envOr(getenv, "BIRDIE_CACHE_DIR", ""), "缓存目录（默认 <data-dir>/cache）")
	fs.StringVar(&c.PublicURL, "public-url", envOr(getenv, "BIRDIE_PUBLIC_URL", ""), "推理面的对外地址，如 https://api.example.com")
	fs.StringVar(&c.CatalogURL, "catalog-url", envOr(getenv, "BIRDIE_CATALOG_URL", DefaultCatalogURL), "模型目录（models.dev api.json）的地址，可以换成镜像；off 表示不联网更新")
	fs.StringVar(&c.adminHeader, "admin-header", envOr(getenv, "BIRDIE_ADMIN_HEADER", ""), "额外的一组管理 header，'Name: value'，明文不落盘")
	fs.StringVar(&c.logLevel, "log-level", envOr(getenv, "BIRDIE_LOG_LEVEL", "info"), "debug / info / warn / error")
	fs.StringVar(&c.LogFile, "log-file", envOr(getenv, "BIRDIE_LOG_FILE", ""), "日志文件（按大小轮转）；默认只写 stderr")
	timeout, err := time.ParseDuration(envOr(getenv, "BIRDIE_SHUTDOWN_TIMEOUT", "30s"))
	if err != nil {
		timeout = -1 // Finish 报错
	}
	fs.DurationVar(&c.ShutdownTimeout, "shutdown-timeout", timeout, "退出时等进行中请求的上限")
	fbt, err := time.ParseDuration(envOr(getenv, "BIRDIE_FIRST_BYTE_TIMEOUT", "55s"))
	if err != nil {
		fbt = -1
	}
	fs.DurationVar(&c.FirstByteTimeout, "first-byte-timeout", fbt, "流式请求开始输出前（排队、换候选、等上游）的上限，超过返回 504；0 表示不限")
	c.TrustedPlugins, c.trustedErr = parseTrusted(getenv("BIRDIE_TRUSTED_PLUGINS"))
}

// BindClient 注册运维子命令找到 Daemon 所需的参数：--data-dir、--control-socket。
func (c *Config) BindClient(fs *flag.FlagSet, getenv Getenv) {
	fs.StringVar(&c.DataDir, "data-dir", envOr(getenv, "BIRDIE_DATA_DIR", DefaultDataDir(getenv)), "数据目录")
	fs.StringVar(&c.ControlSocket, "control-socket", envOr(getenv, "BIRDIE_CONTROL_SOCKET", ""), "本机控制 socket（默认 <data-dir>/birdied.sock）")
}

// Finish 在解析参数之后补上派生的默认值并检查。
func (c *Config) Finish() error {
	var errs []error
	if c.DataDir == "" {
		errs = append(errs, errors.New("no data directory: set --data-dir or BIRDIE_DATA_DIR"))
	} else if abs, err := filepath.Abs(c.DataDir); err == nil {
		c.DataDir = abs
	}
	if c.ControlSocket == "" {
		c.ControlSocket = filepath.Join(c.DataDir, "birdied.sock")
	} else if abs, err := filepath.Abs(c.ControlSocket); err == nil {
		c.ControlSocket = abs
	}
	if err := CheckSocketPath(c.ControlSocket); err != nil {
		errs = append(errs, err)
	}
	if c.trustedErr != nil {
		errs = append(errs, c.trustedErr)
	}
	return errors.Join(errs...)
}

// FinishServe 是 serve 用的 Finish：另外检查监听地址、日志级别等。
func (c *Config) FinishServe() error {
	errs := []error{c.Finish()}
	if c.CacheDir == "" {
		c.CacheDir = filepath.Join(c.DataDir, "cache")
	}
	for name, addr := range map[string]string{"--listen": c.Listen, "--admin-listen": c.AdminListen} {
		if _, _, err := net.SplitHostPort(addr); err != nil {
			errs = append(errs, fmt.Errorf("%s %q: %w", name, addr, err))
		}
	}
	if _, port, _ := net.SplitHostPort(c.Listen); c.Listen == c.AdminListen && port != "0" {
		errs = append(errs, fmt.Errorf("--listen and --admin-listen are both %s; the inference and admin planes need separate ports", c.Listen))
	}
	if c.PublicURL != "" {
		u, err := url.Parse(c.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("--public-url %q: want http(s)://host[:port]", c.PublicURL))
		}
		c.PublicURL = strings.TrimSuffix(c.PublicURL, "/")
	}
	if c.CatalogURL != "off" {
		u, err := url.Parse(c.CatalogURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("--catalog-url %q: want an http(s) URL or off", c.CatalogURL))
		}
	}
	if c.adminHeader != "" {
		h, err := ParseHeader(c.adminHeader)
		if err != nil {
			errs = append(errs, fmt.Errorf("--admin-header / BIRDIE_ADMIN_HEADER: %w", err))
		} else {
			c.AdminHeader = &h
		}
	}
	if err := c.LogLevel.UnmarshalText([]byte(c.logLevel)); err != nil {
		errs = append(errs, fmt.Errorf("--log-level %q: want debug, info, warn or error", c.logLevel))
	}
	if c.FirstByteTimeout < 0 {
		errs = append(errs, errors.New("--first-byte-timeout / BIRDIE_FIRST_BYTE_TIMEOUT: want a duration such as 55s, or 0 for no limit"))
	}
	if c.ShutdownTimeout < 0 {
		errs = append(errs, errors.New("--shutdown-timeout / BIRDIE_SHUTDOWN_TIMEOUT: want a duration such as 30s"))
	}
	return errors.Join(errs...)
}

// DefaultDataDir：macOS / Linux 是 $XDG_CONFIG_HOME/birdie，未设置时 ~/.config/birdie；
// Windows 是 %APPDATA%\birdie。
func DefaultDataDir(getenv Getenv) string {
	if runtime.GOOS == "windows" {
		if a := getenv("APPDATA"); a != "" {
			return filepath.Join(a, "birdie")
		}
	}
	if x := getenv("XDG_CONFIG_HOME"); x != "" && filepath.IsAbs(x) {
		return filepath.Join(x, "birdie")
	}
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "birdie")
}

// maxSocketPath 是 Unix socket 路径的最大长度（不含结尾的 NUL）。
func maxSocketPath() int {
	switch runtime.GOOS {
	case "darwin", "freebsd", "netbsd", "openbsd", "dragonfly":
		return 103
	default: // linux、windows 的 sockaddr_un 都是 108 字节
		return 107
	}
}

// CheckSocketPath 检查 Unix socket 路径的长度。
func CheckSocketPath(p string) error {
	if n, max := len(p), maxSocketPath(); n > max {
		return fmt.Errorf("control socket path is %d bytes, over the system limit of %d: %s\n"+
			"use --control-socket (or BIRDIE_CONTROL_SOCKET) to put it at a shorter path", n, max, p)
	}
	return nil
}

// ParseHeader 解析 `Name: value`。名字必须是合法的 HTTP header 名；值至少 16 个字符，
// 太短的值容易被猜中。
func ParseHeader(s string) (Header, error) {
	name, value, ok := strings.Cut(s, ":")
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	if !ok || name == "" || value == "" {
		return Header{}, errors.New("want 'Name: value'")
	}
	if !ValidHeaderName(name) {
		return Header{}, fmt.Errorf("%q is not a valid header name", name)
	}
	if len(value) < 16 {
		return Header{}, errors.New("the value is shorter than 16 characters; use a long random value")
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return Header{}, errors.New("the value must be printable ASCII without spaces")
		}
	}
	return Header{Name: name, Value: value}, nil
}

// ValidHeaderName 报告 s 是否是 RFC 9110 的 token。
func ValidHeaderName(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

func parseTrusted(s string) ([]TrustedPlugin, error) {
	var out []TrustedPlugin
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\t' }) {
		mod, ver, ok := strings.Cut(f, "@")
		if !ok || mod == "" || ver == "" {
			return nil, fmt.Errorf("BIRDIE_TRUSTED_PLUGINS: %q is not module@version (use @* for any version)", f)
		}
		out = append(out, TrustedPlugin{Module: mod, Version: ver})
	}
	return out, nil
}
