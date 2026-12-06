package atomicfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jorben/birdie/internal/x/lastgood"
	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func TestMissingIsNotExist(t *testing.T) {
	_, err := Read(filepath.Join(t.TempDir(), "none.json"), lastgood.JSON)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want fs.ErrNotExist", err)
	}
}

// 读失败绝不当作空：文件被写成全零（断电），也没有 .bak 时，返回 ErrUnreadable。
func TestCorruptWithoutBakIsUnreadable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(p, make([]byte, 64), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Read(p, lastgood.JSON)
	if !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}

func TestGenerationalFallsBackToPrevious(t *testing.T) {
	lastgood.Reset()
	p := filepath.Join(t.TempDir(), "groups.json")
	for _, v := range []string{`{"v":1}`, `{"v":2}`} {
		if err := Write(p, []byte(v), 0o600, lastgood.JSON, Generational); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Read(p, lastgood.JSON)
	if err != nil || string(b) != `{"v":1}` {
		t.Fatalf("read %q, %v; want the previous generation", b, err)
	}
}

// Mirror：.bak 是刚写入的那一代，回退不会让刚吊销的 key 复活。
func TestMirrorFallsBackToCurrent(t *testing.T) {
	lastgood.Reset()
	p := filepath.Join(t.TempDir(), "keys.json")
	for _, v := range []string{`{"keys":["a","b"]}`, `{"keys":["a"]}`} {
		if err := Write(p, []byte(v), 0o600, lastgood.JSON, Mirror); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p, make([]byte, 20), 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := Read(p, lastgood.JSON)
	if err != nil || string(b) != `{"keys":["a"]}` {
		t.Fatalf("read %q, %v; want the generation just written", b, err)
	}
}

func TestRefusesInvalidContents(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	if err := Write(p, []byte("{"), 0o600, lastgood.JSON, Generational); err == nil {
		t.Fatal("wrote invalid JSON")
	}
	if Exists(p) {
		t.Fatal("file created")
	}
}

func TestRemove(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	for i := 0; i < 2; i++ {
		if err := Write(p, []byte(`{}`), 0o600, lastgood.JSON, Mirror); err != nil {
			t.Fatal(err)
		}
	}
	if err := Remove(p); err != nil {
		t.Fatal(err)
	}
	if Exists(p) || Exists(lastgood.Bak(p)) {
		t.Fatal("left behind")
	}
	if err := Remove(p); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}
