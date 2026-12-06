// Package routing 是推理面的路由状态（docs/m1/01-plan.md §7.3、§7.4 G4–G6）：失败分类和冷却、
// 亲和、每个 key 的并发和排队、key 之间的顺序策略、路由 trace。gateway 用它安排候选和记结果，
// 这里不发请求。
package routing

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 失败的分类。
const (
	// WhyAuth：key 无效、被停用（401、403）。走冷却阶梯
	WhyAuth = "auth"
	// WhyCredit：余额不足、花费上限（402 或错误里说了余额）。走冷却阶梯
	WhyCredit = "credit"
	// WhyQuota：套餐额度用完（429 且说了额度 / 用量上限）
	WhyQuota = "quota"
	// WhyRate：限流（其他 429）
	WhyRate = "rate"
	// WhyOverloaded：厂商过载（529、说了 overloaded 的 503）
	WhyOverloaded = "overloaded"
	// WhyServer：5xx、连不上、断流、停滞
	WhyServer = "server"
	// WhyInvalid：请求本身的问题（400、404、413、422……）：不换候选、不冷却
	WhyInvalid = "invalid"
	// WhyCanceled：客户端走了
	WhyCanceled = "canceled"
	// WhyTimeout：流式请求首字节前超过了等待上限
	WhyTimeout = "timeout"
	// WhyBusy：并发满了，排队也没等到
	WhyBusy = "busy"
)

// Failure 是一次尝试失败的分类结果。
type Failure struct {
	Why        string
	Status     int
	Message    string
	RetryAfter time.Duration // 上游说的什么时候可以再试，0 表示没说
}

// Failover 报告这类失败是否换下一个候选。请求本身的问题换了也一样，客户端走了也不用再试。
func (f Failure) Failover() bool {
	switch f.Why {
	case WhyInvalid, WhyCanceled, WhyTimeout:
		return false
	}
	return true
}

// KeySpecific 报告这类失败是否立即记这个 key 的冷却。5xx、过载、断流可能是上游或请求的问题，
// 先不记：同一请求换了 key 成功了，才说明是这个 key 的问题（docs/m1/03-lessons.md §6 第 5 条）。
func (f Failure) KeySpecific() bool {
	switch f.Why {
	case WhyAuth, WhyCredit, WhyQuota, WhyRate:
		return true
	}
	return false
}

// Deferred 报告这类失败是否等请求结束后再决定记不记冷却。
func (f Failure) Deferred() bool { return f.Why == WhyServer || f.Why == WhyOverloaded }

var (
	creditWords   = []string{"insufficient_balance", "insufficient balance", "insufficient_quota", "balance", "credit", "余额", "欠费", "arrears", "billing", "payment"}
	quotaWords    = []string{"quota", "usage limit", "limit reached", "plan limit", "额度", "用量", "resets at", "reset at", "weekly", "daily limit", "monthly"}
	overloadWords = []string{"overload", "过载", "capacity"}
	minuteWords   = []string{"per minute", "rpm", "tpm", "requests per", "tokens per", "rate limit", "rate_limit", "too many requests", "频率", "速率"}
)

func has(body []byte, words []string) bool {
	lower := bytes.ToLower(body)
	for _, w := range words {
		if bytes.Contains(lower, []byte(w)) {
			return true
		}
	}
	return false
}

// Classify 按状态码和错误体给上游的失败分类。只在确认失败后调用（docs/m1/03-lessons.md §6 第 5 条：
// 不为了分类去读成功的回复）。retryAfter 是 Retry-After 头。
func Classify(status int, body []byte, retryAfter string) Failure {
	f := Failure{Status: status, RetryAfter: parseRetryAfter(retryAfter)}
	switch {
	case status == http.StatusPaymentRequired:
		f.Why = WhyCredit
	case status == http.StatusUnauthorized:
		f.Why = WhyAuth
	case status == http.StatusForbidden:
		// 403 也可能是余额（部分厂商）或地区限制；地区限制换 key 也没用，但这里不细分
		f.Why = WhyAuth
		if has(body, creditWords) {
			f.Why = WhyCredit
		}
	case status == http.StatusTooManyRequests:
		switch {
		case has(body, creditWords) && !has(body, minuteWords):
			f.Why = WhyCredit
		case has(body, quotaWords) && !has(body, minuteWords):
			f.Why = WhyQuota
		default:
			f.Why = WhyRate
		}
	case status == 529, status == http.StatusServiceUnavailable && has(body, overloadWords):
		f.Why = WhyOverloaded
	case status >= 500:
		f.Why = WhyServer
	case status == http.StatusRequestTimeout:
		f.Why = WhyServer
	case status >= 400:
		f.Why = WhyInvalid
	default:
		f.Why = WhyServer
	}
	return f
}

// parseRetryAfter 读 Retry-After：秒数或 HTTP 日期。
func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
		return time.Duration(n * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// StreamFailure 把流里的错误事件（Anthropic 的 overloaded_error 等）当作上游失败分类。
func StreamFailure(errType, msg string) Failure {
	t := strings.ToLower(errType)
	switch {
	case strings.Contains(t, "overload"):
		return Failure{Why: WhyOverloaded, Status: 529, Message: msg}
	case strings.Contains(t, "rate"):
		return Failure{Why: WhyRate, Status: 429, Message: msg}
	case strings.Contains(t, "auth") || strings.Contains(t, "permission"):
		return Failure{Why: WhyAuth, Status: 401, Message: msg}
	case strings.Contains(t, "invalid"):
		return Failure{Why: WhyInvalid, Status: 400, Message: msg}
	}
	return Failure{Why: WhyServer, Status: 502, Message: msg}
}
