// Package plugin 是 birdie 订阅插件的接口（docs/architecture.md §2.4、docs/m1/01-plan.md §9.1）。
//
// 插件是独立的 Go module，只依赖这个模块，在 init() 里调用 Register；birdie-build 把它编进
// birdied。插件 id 绑定到调用 Register 的包所在的模块（D24）。v0 阶段不承诺兼容。
//
// 这个模块只依赖标准库（D23）。
package plugin

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/plugin/decl"
)

// Factory 创建插件实例。宿主只在插件被确认之后调用它（D26）。
type Factory func(h Host) (Plugin, error)

// Host 是宿主给插件的能力。
type Host interface {
	// DataDir 是插件专属的数据目录（<data-dir>/plugins/<id>/），已经创建好
	DataDir() string
	// Logger 输出时已经过滤凭证
	Logger() *slog.Logger
	// HTTPClient 遵循 HTTPS_PROXY 等环境变量；不设总超时，用 context 控制
	HTTPClient() *http.Client
	// Settings 是账号的设置，schema 由 Info.Settings 声明；没设的项取默认值
	Settings(account string) Settings
	// Progress 推送后台任务的进度（SSE plugin.progress）
	Progress(account string, p decl.Progress)
}

// Settings 是一个账号的设置值。
type Settings map[string]any

// String 返回字符串设置；不是字符串时为空。
func (s Settings) String(key string) string {
	v, _ := s[key].(string)
	return v
}

// Bool 返回布尔设置。
func (s Settings) Bool(key string) bool {
	v, _ := s[key].(bool)
	return v
}

// Number 返回数字设置。
func (s Settings) Number(key string) float64 {
	switch v := s[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	}
	return 0
}

// Credential 是一个账号的凭证，由宿主加密保管，每次调用时传给插件。
type Credential struct {
	// Account 是宿主分配的账号 id，由宿主填写；插件用它调用 Host.Settings / Host.Progress
	Account string
	// Subject 是厂商一侧稳定的账号标识，插件在 Finish 里填写，不能为空。宿主按（插件 id，Subject）
	// 识别账号：相同就更新原账号，重新授权就是这样完成的
	Subject string
	// Display 是显示名（如邮箱）
	Display string
	// Data 是插件自己的内容（token 等），宿主不解析
	Data []byte
	// RefreshAfter 是建议的下次刷新时间：宿主过了它、或 Do 返回 ErrUnauthorized 时才调用 Refresh；
	// 零值表示只在 ErrUnauthorized 时刷新
	RefreshAfter time.Time
}

// Info 是插件的基本信息和界面声明。
type Info = decl.Info

// AuthStart 是 Authorize 的结果。
type AuthStart struct {
	// AuthID 是插件自己用来找回这次授权（PKCE verifier、state、设备码）的 id，Finish 时传回
	AuthID string
	// URL 是要在浏览器里打开的地址，必须是 https://（宿主检查，D35）
	URL string
	// UserCode 是设备码方式要用户输入的码
	UserCode     string
	Instructions string
	// ExpiresAt 是这次授权的有效期；零值时宿主按 15 分钟算
	ExpiresAt time.Time
}

// Model 是插件账号可用的一个模型。
type Model struct {
	ID        string
	Name      string
	Context   int
	MaxOutput int
	Reasoning bool
	Efforts   []string
}

// Request 是交给 Do 的请求：已经是插件声明的协议的请求体。
type Request struct {
	// Model 是发给上游的模型 id（客户端写 <plugin-id>/<model> 时的 <model>）
	Model string
	// Stream 报告客户端要流式回复
	Stream bool
	// Body 是 Info.Protocol 协议的请求体（JSON）
	Body []byte
	// Header 是客户端请求里插件可能用到的头（anthropic-beta、会话头等）；不含客户端的 API Key
	Header http.Header
}

// Plugin 是一个订阅上游。
//
// 宿主在每个入口都 recover：插件 panic 时记日志、把账号标为 error，其他请求不受影响。
type Plugin interface {
	Info() Info
	// Authorize 开始一次新授权；method 是 Info.Auth 里的 ID
	Authorize(ctx context.Context, method string) (AuthStart, error)
	// Finish 完成授权。paste 方式的 input 是用户粘贴的原文（回调地址或授权码），可以用 ParseCallback 解析；
	// device 方式的 input 为空，插件在这里轮询厂商，直到完成、过期或 ctx 结束
	Finish(ctx context.Context, authID, input string) (Credential, error)
	// Refresh 刷新凭证。宿主对同一账号串行调用，ctx 不随触发它的请求取消（有上限）
	Refresh(ctx context.Context, c Credential) (Credential, error)
	Models(ctx context.Context, c Credential) ([]Model, error)
	// Do 发一次请求。凭证失效时返回 ErrUnauthorized（或上游的 401 回复），宿主刷新一次再重试；
	// 回复按 Info.Protocol 解析
	Do(ctx context.Context, c Credential, req *Request) (*http.Response, error)
}

// Quoter 是可选能力：查询额度。
type Quoter interface {
	Quota(ctx context.Context, c Credential) (decl.Quota, error)
}

// Registration 是一次 Register。
type Registration struct {
	ID      string
	Factory Factory
	// Package 是调用 Register 的包的导入路径，宿主据此找到模块（D24）
	Package string
	// Err 是注册本身的问题（id 不合法、同一个包重复注册），宿主启动时报出来
	Err error
}

var (
	mu   sync.Mutex
	regs []Registration
)

// idPattern 和 provider id 相同：两者共用一个命名空间（docs/m1/01-plan.md §6.1）。
var idPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Register 注册插件，在插件包的 init() 里调用。id 是模型名的前缀（<id>/<model>），
// 只能是小写字母、数字和 -，最长 32 个字符，不能是 group、auto。
func Register(id string, f Factory) {
	r := Registration{ID: id, Factory: f, Package: callerPackage(2)}
	switch {
	case !idPattern.MatchString(id) || id == "group" || id == "auto":
		r.Err = fmt.Errorf("plugin id %q: want [a-z0-9-]{1,32}, not group or auto", id)
	case f == nil:
		r.Err = fmt.Errorf("plugin %q: nil factory", id)
	}
	mu.Lock()
	defer mu.Unlock()
	regs = append(regs, r)
}

// Registrations 返回全部注册（宿主用）。
func Registrations() []Registration {
	mu.Lock()
	defer mu.Unlock()
	return append([]Registration(nil), regs...)
}

// callerPackage 返回调用栈上第 skip 层函数所在的包。函数名形如
// github.com/org/repo/pkg.init.0；包路径最后一段里的 . 被转义成 %2e，所以最后一个 / 之后
// 的第一个 . 前面就是包路径。
func callerPackage(skip int) string {
	pc, _, _, ok := runtime.Caller(skip)
	if !ok {
		return ""
	}
	fn := runtime.FuncForPC(pc)
	if fn == nil {
		return ""
	}
	return packageOf(fn.Name())
}

func packageOf(funcName string) string {
	slash := strings.LastIndexByte(funcName, '/')
	dot := strings.IndexByte(funcName[slash+1:], '.')
	if dot < 0 {
		return funcName
	}
	return strings.ReplaceAll(funcName[:slash+1+dot], "%2e", ".")
}
