package group

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jorben/birdie/internal/x/testenv"
	"github.com/jorben/birdie/pkg/api"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func newStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Load(filepath.Join(dir, File), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	s.ProviderExists = func(id string) bool { return id == "ds" || id == "kimi" || id == "codex" }
	return s
}

func TestValidation(t *testing.T) {
	s := newStore(t, t.TempDir())
	bad := map[string]api.GroupSpec{
		"bad id":         {ID: "Daily", Members: []string{"ds/m"}},
		"no members":     {ID: "x"},
		"dup member":     {ID: "x", Members: []string{"ds/m", "ds/m"}},
		"no model":       {ID: "x", Members: []string{"ds/"}},
		"bare name":      {ID: "x", Members: []string{"deepseek-v4"}},
		"unknown prov":   {ID: "x", Members: []string{"nope/m"}},
		"routing":        {ID: "x", Members: []string{"ds/m"}, Routing: "random"},
		"missing group":  {ID: "x", Members: []string{"group/nope"}},
		"bad group id":   {ID: "x", Members: []string{"group/Bad"}},
		"multiline note": {ID: "x", Members: []string{"ds/m"}, Note: "a\nb"},
	}
	for name, spec := range bad {
		if _, err := s.Create(spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	g, err := s.Create(api.GroupSpec{ID: "daily", Members: []string{" ds/deepseek-v4-pro:high ", "codex/gpt-5.5", "auto/qwen3:8b"}})
	if err != nil || g.Name != "daily" || g.Routing != "order" || g.Revision != 1 || g.Members[0] != "ds/deepseek-v4-pro:high" {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := s.Create(api.GroupSpec{ID: "daily", Members: []string{"ds/m"}}); !errors.Is(err, ErrIDConflict) {
		t.Fatalf("dup id: %v", err)
	}
}

func TestSplitEffort(t *testing.T) {
	for in, want := range map[string][2]string{
		"ds/m:high": {"ds/m", "high"}, "ds/m:off": {"ds/m", "none"}, "ollama/qwen3:8b": {"ollama/qwen3:8b", ""}, "ds/m": {"ds/m", ""},
		"auto/qwen3:8b:low": {"auto/qwen3:8b", "low"},
	} {
		if b, e := SplitEffort(in); b != want[0] || e != want[1] {
			t.Errorf("%s: %s %s", in, b, e)
		}
	}
}

// 嵌套：引用的组要存在，不能成环；被引用的组不能删除；改名时引用它的成员一起改。
func TestNestingRenameDelete(t *testing.T) {
	dir := t.TempDir()
	s := newStore(t, dir)
	s.Create(api.GroupSpec{ID: "fast", Members: []string{"ds/flash"}})
	outer, err := s.Create(api.GroupSpec{ID: "outer", Members: []string{"group/fast", "kimi/k2"}})
	if err != nil {
		t.Fatal(err)
	}
	fast, _ := s.Get("fast")
	// fast 引用 outer：成环
	if _, err := s.Update("fast", api.GroupSpec{Members: []string{"group/outer"}, Revision: fast.Revision}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("loop: %v", err)
	}
	if _, err := s.Update("fast", api.GroupSpec{Members: []string{"group/fast"}, Revision: fast.Revision}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("self: %v", err)
	}
	if err := s.Delete("fast"); !errors.Is(err, ErrInUse) || !strings.Contains(err.Error(), "group/outer") {
		t.Fatalf("delete referenced: %v", err)
	}
	if _, err := s.Update("fast", api.GroupSpec{Members: []string{"ds/flash"}, Revision: fast.Revision + 3}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale: %v", err)
	}
	renamed, err := s.Update("fast", api.GroupSpec{ID: "quick", Members: []string{"ds/flash"}, Revision: fast.Revision})
	if err != nil || renamed.ID != "quick" || renamed.Revision != 2 {
		t.Fatalf("%+v %v", renamed, err)
	}
	o, _ := s.Get("outer")
	if o.Members[0] != "group/quick" || o.Revision != outer.Revision+1 {
		t.Fatalf("reference not renamed: %+v", o)
	}
	// 重新加载
	s2 := newStore(t, dir)
	if g, ok := s2.Get("outer"); !ok || g.Members[0] != "group/quick" {
		t.Fatalf("after reload %+v", g)
	}
	if err := s2.Delete("outer"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("quick"); err != nil {
		t.Fatal(err)
	}
	if err := s2.Delete("quick"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("twice: %v", err)
	}
}

// provider 被组引用时不能删除；provider 改名时成员跟着改（带档位后缀的也改，别的 provider 不动）。
func TestProviderReferences(t *testing.T) {
	s := newStore(t, t.TempDir())
	changes := 0
	s.OnChange = func() { changes++ }
	s.Create(api.GroupSpec{ID: "a", Members: []string{"ds/m:high", "kimi/k2"}})
	s.Create(api.GroupSpec{ID: "b", Members: []string{"kimi/k2"}})
	if err := s.CanDeleteProvider("ds"); err == nil || !strings.Contains(err.Error(), "group/a") || strings.Contains(err.Error(), "group/b") {
		t.Fatalf("%v", err)
	}
	if err := s.CanDeleteProvider("codex"); err != nil {
		t.Fatal(err)
	}
	if err := s.CanDeleteProvider("d"); err != nil {
		t.Fatalf("prefix of another id matched: %v", err)
	}
	before := changes
	s.RenameProvider("ds", "deepseek")
	a, _ := s.Get("a")
	b, _ := s.Get("b")
	if a.Members[0] != "deepseek/m:high" || a.Members[1] != "kimi/k2" || a.Revision != 2 || b.Revision != 1 || changes != before+1 {
		t.Fatalf("%+v %+v", a, b)
	}
	s.RenameProvider("nobody", "x")
	if changes != before+1 {
		t.Fatal("rename that touched nothing reported a change")
	}
}

func TestBrokenFileRefusesToStart(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, File), []byte("{nope"), 0o600)
	if _, err := Load(filepath.Join(dir, File), slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("broken groups.json read as empty")
	}
}
