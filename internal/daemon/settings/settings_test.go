package settings

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, File)
	quiet := slog.New(slog.DiscardHandler)
	s, err := Load(path, 55*time.Second, quiet)
	if err != nil {
		t.Fatal(err)
	}
	// 从没设置过：启动参数的值
	if g := s.Get(); g.FirstByteTimeout != "55s" || g.UsageRetentionMonths != 0 || g.Revision != 0 {
		t.Fatalf("%+v", g)
	}
	changes := 0
	s.OnChange = func() { changes++ }
	for _, bad := range []api.Settings{{FirstByteTimeout: "soon"}, {FirstByteTimeout: "-1s"}, {FirstByteTimeout: "11m"}, {FirstByteTimeout: "0", UsageRetentionMonths: -1}, {FirstByteTimeout: "0", UsageRetentionMonths: 121}} {
		if _, err := s.Update(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	g, err := s.Update(api.Settings{FirstByteTimeout: "0", UsageRetentionMonths: 6})
	if err != nil || g.FirstByteTimeout != "0" || g.UsageRetentionMonths != 6 || g.Revision != 1 || s.FirstByteTimeout() != 0 || changes != 1 {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := s.Update(api.Settings{FirstByteTimeout: "30s"}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale: %v", err)
	}
	// 写进文件之后启动参数不再起作用
	s2, _ := Load(path, 99*time.Second, quiet)
	if s2.FirstByteTimeout() != 0 || s2.RetentionMonths() != 6 {
		t.Fatalf("%+v", s2.Get())
	}
	if g, _ := s2.Update(api.Settings{FirstByteTimeout: "90s", UsageRetentionMonths: 6, Revision: 1}); g.FirstByteTimeout != "1m30s" {
		t.Fatalf("%+v", g)
	}
	// 文件坏了：不当作空，回退到上一份好的（§4.3）
	os.WriteFile(path, []byte("{nope"), 0o600)
	if s3, err := Load(path, 0, quiet); err != nil || s3.RetentionMonths() != 6 {
		t.Fatalf("broken settings.json: %v", err)
	}
}
