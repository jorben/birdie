// Package settings 是实例级设置（settings.json，docs/m1/01-plan.md §8.2）：流式请求首字节前的
// 等待上限、用量账本保留几个月。从没设置过的项取启动参数的默认值。
package settings

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jorben/birdie/internal/daemon/store"
	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/pkg/api"
)

// File 是数据目录里的文件名。
const File = "settings.json"

// 上限。
const (
	MaxFirstByteTimeout = 10 * time.Minute
	MaxRetentionMonths  = 120
)

// 错误。
var (
	ErrRevisionConflict = errors.New("revision conflict")
	ErrInvalid          = errors.New("invalid settings")
)

// file 是 settings.json：没设置过的项不写（nil），这时取默认值。
type file struct {
	Version              int       `json:"version"`
	FirstByteTimeout     *string   `json:"firstByteTimeout,omitempty"`
	UsageRetentionMonths *int      `json:"usageRetentionMonths,omitempty"`
	Revision             int64     `json:"revision"`
	UpdatedAt            time.Time `json:"updatedAt,omitzero"`
}

// Store 是实例级设置。并发安全。
type Store struct {
	path string
	log  *slog.Logger
	// defFBT 是启动参数给的首字节等待上限
	defFBT time.Duration

	mu sync.RWMutex
	f  file

	// OnChange 在设置变化后调用（发 SSE），可以为 nil
	OnChange func()
}

// Load 读 settings.json（不存在时全部用默认值）。读不出时返回错误，Daemon 拒绝启动。
func Load(path string, firstByteTimeout time.Duration, log *slog.Logger) (*Store, error) {
	s := &Store{path: path, log: log, defFBT: firstByteTimeout}
	if _, err := store.ReadJSON(path, &s.f); err != nil {
		return nil, fmt.Errorf("settings: %w", err)
	}
	if s.f.FirstByteTimeout != nil {
		if _, err := parseFBT(*s.f.FirstByteTimeout); err != nil {
			return nil, fmt.Errorf("settings: firstByteTimeout: %w", err)
		}
	}
	return s, nil
}

func parseFBT(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "0" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q: want a duration such as 55s or 2m, or 0 for no limit", v)
	}
	if d > MaxFirstByteTimeout {
		return 0, fmt.Errorf("%q is over %s", v, MaxFirstByteTimeout)
	}
	return d, nil
}

// FirstByteTimeout 是现在的首字节等待上限，0 表示不限。
func (s *Store) FirstByteTimeout() time.Duration {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.FirstByteTimeout == nil {
		return s.defFBT
	}
	d, _ := parseFBT(*s.f.FirstByteTimeout)
	return d
}

// RetentionMonths 是用量账本保留的月数，0 表示一直保留。
func (s *Store) RetentionMonths() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.f.UsageRetentionMonths == nil {
		return 0
	}
	return *s.f.UsageRetentionMonths
}

// Get 返回现在生效的设置。
func (s *Store) Get() api.Settings {
	s.mu.RLock()
	rev, at := s.f.Revision, s.f.UpdatedAt
	s.mu.RUnlock()
	fbt := "0"
	if d := s.FirstByteTimeout(); d > 0 {
		fbt = d.String()
	}
	return api.Settings{FirstByteTimeout: fbt, UsageRetentionMonths: s.RetentionMonths(), Revision: rev, UpdatedAt: at}
}

// Update 整体替换设置（PUT）。in.Revision 必须等于当前值；两项都写进文件，之后启动参数不再起作用。
func (s *Store) Update(in api.Settings) (api.Settings, error) {
	fbt, err := parseFBT(in.FirstByteTimeout)
	if err != nil {
		return api.Settings{}, fmt.Errorf("%w: firstByteTimeout %v", ErrInvalid, err)
	}
	if in.UsageRetentionMonths < 0 || in.UsageRetentionMonths > MaxRetentionMonths {
		return api.Settings{}, fmt.Errorf("%w: usageRetentionMonths: want 0 (keep everything) to %d", ErrInvalid, MaxRetentionMonths)
	}
	s.mu.Lock()
	if in.Revision != s.f.Revision {
		have := s.f.Revision
		s.mu.Unlock()
		return api.Settings{}, fmt.Errorf("%w (have revision %d, request has %d)", ErrRevisionConflict, have, in.Revision)
	}
	fv := "0"
	if fbt > 0 {
		fv = fbt.String()
	}
	months := in.UsageRetentionMonths
	next := file{Version: store.FormatVersion, FirstByteTimeout: &fv, UsageRetentionMonths: &months,
		Revision: s.f.Revision + 1, UpdatedAt: time.Now().UTC().Truncate(time.Second)}
	if err := store.WriteJSON(s.path, next, 0o600, atomicfile.Generational); err != nil {
		s.mu.Unlock()
		return api.Settings{}, err
	}
	s.f = next
	s.mu.Unlock()
	s.log.Info("settings updated", "firstByteTimeout", fv, "usageRetentionMonths", months, "revision", next.Revision)
	if s.OnChange != nil {
		s.OnChange()
	}
	return s.Get(), nil
}
