package instances

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/jorben/birdie/pkg/api"
	"github.com/jorben/birdie/pkg/client"
)

// Status 是实例的连接状态（§4.4）。
type Status string

const (
	StatusConnecting   Status = "connecting"
	StatusOnline       Status = "online"
	StatusOffline      Status = "offline"      // 连不上，或事件流断了，正在重试
	StatusUnauthorized Status = "unauthorized" // 401，而且没法自动恢复
	StatusIncompatible Status = "incompatible" // apiVersion 和桌面端的不一致
)

// State 是一次状态变化。
type State struct {
	Status Status
	// Info 是最近一次连上时的 /api/v1/info（离线时仍是上一次的，页面靠它保留最后的数据）
	Info *api.Info
	// Err 是离线、未授权、不兼容的原因
	Err error
}

// Options 配置一个实例的连接。
type Options struct {
	Instance Instance
	Secrets  Secrets
	// APIVersion 是桌面端要求的管理 API 版本。M2 期间是 0.x，必须完全一致（§4.4）。
	APIVersion string
	// AdminURL 返回现在的管理地址。本地实例每次从 runtime.json 读（Daemon 换过端口）；
	// nil 时用 Instance.AdminURL。
	AdminURL func() (string, error)
	// Rotate 在管理 header 失效（401）或钥匙串里没有值时换一组新的（本地实例：经控制 socket
	// 执行 birdied admin-header rotate，§4.4）。nil 时（远端实例）只能报 unauthorized。
	Rotate func(ctx context.Context) (api.AdminHeaderSecret, error)
	// OnState、OnEvent 在 Conn 自己的 goroutine 上按顺序调用，不能阻塞太久；界面用 mygo.RunOnMain
	// 转到主线程。OnEvent 收到的事件包括 resync（重新拉取全部数据），每次没法补发错过的事件时都有一条，
	// 包括第一次连上。ping 不转发。
	OnState func(State)
	OnEvent func(api.Event)
	// PingTimeout：这么久没收到任何事件（Daemon 每 15 秒一次 ping）就当作断线。默认 45 秒。
	PingTimeout time.Duration
	// HTTPClient 用于管理 API 的普通请求；nil 时用 pkg/client 的默认值。
	HTTPClient *http.Client
}

// Conn 是到一个实例的连接：一个 pkg/client 加一条 SSE，断了就退避重连。
type Conn struct {
	o Options

	mu     sync.Mutex
	cl     *client.Client
	state  State
	lastID uint64
	daemon string // 上一次连上的 Daemon instanceId
}

// NewConn 建一个连接；Run 之前它是 connecting。
func NewConn(o Options) *Conn {
	if o.PingTimeout <= 0 {
		o.PingTimeout = 45 * time.Second
	}
	return &Conn{o: o, state: State{Status: StatusConnecting}}
}

// Client 是现在可用的客户端；还没连上过时为 nil。离线时仍返回上一次的，请求会失败。
func (c *Conn) Client() *client.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cl
}

// State 是现在的状态。
func (c *Conn) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

func (c *Conn) setState(s State) {
	c.mu.Lock()
	if s.Info == nil {
		s.Info = c.state.Info
	}
	same := c.state.Status == s.Status && errText(c.state.Err) == errText(s.Err) && c.state.Info == s.Info
	c.state = s
	c.mu.Unlock()
	if !same && c.o.OnState != nil {
		c.o.OnState(s)
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// 重连的退避：从 backoffMin 起每次翻倍，最多 backoffMax；连上后从头来。
var (
	backoffMin = 500 * time.Millisecond
	backoffMax = 10 * time.Second
)

// ErrIncompatible：实例的 apiVersion 和桌面端要求的不一致。
type ErrIncompatible struct{ Have, Want string }

func (e *ErrIncompatible) Error() string {
	return fmt.Sprintf("instance speaks admin API %s, this app needs %s", e.Have, e.Want)
}

// Run 保持连接，直到 ctx 结束。
func (c *Conn) Run(ctx context.Context) {
	wait := backoffMin
	for ctx.Err() == nil {
		connected := c.once(ctx)
		if ctx.Err() != nil {
			return
		}
		if connected {
			wait = backoffMin
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(wait*2, backoffMax)
	}
}

// once 连一次并读事件流，直到断开。返回这一次是否连上过（连上过就从最短的退避重来）。
func (c *Conn) once(ctx context.Context) bool {
	cl, info, err := c.connect(ctx)
	if err != nil {
		var inc *ErrIncompatible
		switch {
		case errors.As(err, &inc):
			c.setState(State{Status: StatusIncompatible, Info: &info, Err: err})
		case client.IsCode(err, api.CodeUnauthorized):
			c.setState(State{Status: StatusUnauthorized, Err: err})
		default:
			c.setState(State{Status: StatusOffline, Err: err})
		}
		return false
	}
	c.mu.Lock()
	c.cl = cl
	if c.daemon != "" && c.daemon != info.InstanceID {
		// 同一个地址换了一个 Daemon（另一个数据目录）：补发无从谈起。Daemon 自己也会对不认识的
		// id 回 resync（事件 id 从进程启动的时刻起算），这里只是不依赖那一点
		c.lastID = 0
	}
	c.daemon = info.InstanceID
	lastID := c.lastID
	c.mu.Unlock()

	es, err := cl.Events(ctx, lastID)
	if err != nil {
		c.setState(State{Status: StatusOffline, Info: &info, Err: err})
		return false
	}
	defer es.Close()
	c.setState(State{Status: StatusOnline, Info: &info})
	if lastID == 0 {
		c.emit(api.Event{Type: api.EventResync, Data: []byte("{}")}) // 第一次连上：拉取全部
	}
	// ping 超时：读事件的 goroutine 之外有一个计时器，到点就关掉流，让 Next 返回
	timer := time.AfterFunc(c.pingTimeout(), func() { es.Close() })
	defer timer.Stop()
	for {
		ev, err := es.Next()
		if err != nil {
			if ctx.Err() == nil {
				if errors.Is(err, io.EOF) {
					err = errors.New("the event stream ended")
				}
				c.setState(State{Status: StatusOffline, Err: err})
			}
			c.mu.Lock()
			c.lastID = es.LastID
			c.mu.Unlock()
			return true
		}
		timer.Reset(c.pingTimeout())
		c.mu.Lock()
		c.lastID = es.LastID
		c.mu.Unlock()
		if ev.Type == api.EventPing {
			continue
		}
		c.emit(ev)
	}
}

func (c *Conn) pingTimeout() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.o.PingTimeout
}

func (c *Conn) emit(ev api.Event) {
	if c.o.OnEvent != nil {
		c.o.OnEvent(ev)
	}
}

// connect 取地址和管理 header，请求 /info 并检查兼容性。401 或钥匙串里没有值时，能 rotate 的
// 先 rotate 一次再试。
func (c *Conn) connect(ctx context.Context) (*client.Client, api.Info, error) {
	url := c.o.Instance.AdminURL
	if c.o.AdminURL != nil {
		u, err := c.o.AdminURL()
		if err != nil {
			return nil, api.Info{}, err
		}
		url = u
	}
	header := c.o.Instance.Header
	value, err := c.o.Secrets.Get(SecretKey(c.o.Instance.ID))
	rotated := false
	if errors.Is(err, ErrNoSecret) && c.o.Rotate != nil {
		if header, value, err = c.rotate(ctx); err != nil {
			return nil, api.Info{}, err
		}
		rotated = true
	} else if errors.Is(err, ErrNoSecret) {
		return nil, api.Info{}, &client.Error{Status: http.StatusUnauthorized, Code: api.CodeUnauthorized, Message: "no admin header stored for this instance"}
	} else if err != nil {
		return nil, api.Info{}, fmt.Errorf("read the admin header: %w", err)
	}
	for {
		var opts []client.Option
		if c.o.HTTPClient != nil {
			opts = append(opts, client.WithHTTPClient(c.o.HTTPClient))
		}
		cl := client.New(url, header, string(value), opts...)
		info, err := cl.Info(ctx)
		if client.IsCode(err, api.CodeUnauthorized) && c.o.Rotate != nil && !rotated {
			if header, value, err = c.rotate(ctx); err != nil {
				return nil, api.Info{}, err
			}
			rotated = true
			continue
		}
		if err != nil {
			return nil, api.Info{}, err
		}
		if info.APIVersion != c.o.APIVersion {
			return nil, info, &ErrIncompatible{Have: info.APIVersion, Want: c.o.APIVersion}
		}
		return cl, info, nil
	}
}

// rotate 换一组管理 header，存进钥匙串。
func (c *Conn) rotate(ctx context.Context) (string, []byte, error) {
	sec, err := c.o.Rotate(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("renew the admin header: %w", err)
	}
	if err := c.o.Secrets.Set(SecretKey(c.o.Instance.ID), []byte(sec.Value)); err != nil {
		return "", nil, fmt.Errorf("store the admin header: %w", err)
	}
	return sec.Header, []byte(sec.Value), nil
}
