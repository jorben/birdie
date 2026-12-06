package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jorben/birdie/internal/x/atomicfile"
	"github.com/jorben/birdie/internal/x/lastgood"
	"github.com/jorben/birdie/internal/x/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func open(t *testing.T, dir string) *Dir {
	t.Helper()
	d, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestOpenLocksExclusively(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	d := open(t, dir)
	if _, err := Open(dir); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Open: %v, want ErrLocked", err)
	}
	d.Close()
	d2, err := Open(dir)
	if err != nil {
		t.Fatalf("Open after Close: %v", err)
	}
	d2.Close()
}

func TestOpenRestrictsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 用 ACL，不看权限位")
	}
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	open(t, dir)
	fi, _ := os.Stat(dir)
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("mode = %v, want 0700", fi.Mode().Perm())
	}
}

func TestInstanceIsStable(t *testing.T) {
	dir := t.TempDir()
	d := open(t, dir)
	a, err := d.Instance()
	if err != nil || a.ID == "" {
		t.Fatalf("%+v, %v", a, err)
	}
	b, err := d.Instance()
	if err != nil || b.ID != a.ID {
		t.Fatalf("second read %+v, %v; want %s", b, err, a.ID)
	}
}

// instance.json 损坏且没有 .bak 时报错，而不是悄悄生成一个新的 instanceId。
func TestInstanceUnreadableIsAnError(t *testing.T) {
	dir := t.TempDir()
	d := open(t, dir)
	if err := os.WriteFile(d.File(InstanceFile), make([]byte, 30), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Instance(); !errors.Is(err, atomicfile.ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}

func TestSecretKey(t *testing.T) {
	d := open(t, t.TempDir())
	k1, created, err := d.SecretKey()
	if err != nil || !created || len(k1) != KeySize {
		t.Fatalf("%d bytes, created %v, %v", len(k1), created, err)
	}
	k2, created, err := d.SecretKey()
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatalf("second read changed the key (created %v, %v)", created, err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(d.File(SecretFile))
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v", fi.Mode().Perm())
		}
	}
	if err := os.WriteFile(d.File(SecretFile), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.SecretKey(); err == nil {
		t.Fatal("a damaged secret.key was accepted")
	}
}

func TestSealer(t *testing.T) {
	key := bytes.Repeat([]byte{7}, KeySize)
	s, err := NewSealer(key)
	if err != nil {
		t.Fatal(err)
	}
	sealed := s.Seal([]byte("sk-secret"))
	if !IsSealed(sealed) || bytes.Contains([]byte(sealed), []byte("sk-secret")) {
		t.Fatalf("sealed = %q", sealed)
	}
	if got, err := s.Open(sealed); err != nil || string(got) != "sk-secret" {
		t.Fatalf("open %q, %v", got, err)
	}
	if sealed == s.Seal([]byte("sk-secret")) {
		t.Fatal("two seals of the same value are equal: nonce reused")
	}
	other, _ := NewSealer(bytes.Repeat([]byte{8}, KeySize))
	if _, err := other.Open(sealed); !errors.Is(err, ErrUndecryptable) {
		t.Fatalf("another key: %v", err)
	}
}

func TestJSONVersion(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	type file struct {
		Version int    `json:"version"`
		Name    string `json:"name"`
	}
	var v file
	if found, err := ReadJSON(p, &v); found || err != nil {
		t.Fatalf("missing: found %v, %v", found, err)
	}
	if err := WriteJSON(p, file{Name: "a"}, 0o600, atomicfile.Generational); err == nil {
		t.Fatal("wrote a file without version")
	}
	if err := WriteJSON(p, file{Version: FormatVersion, Name: "a"}, 0o600, atomicfile.Generational); err != nil {
		t.Fatal(err)
	}
	if found, err := ReadJSON(p, &v); !found || err != nil || v.Name != "a" {
		t.Fatalf("%+v found %v, %v", v, found, err)
	}
	if err := atomicfile.Write(p, []byte(`{"version":2}`), 0o600, lastgood.JSON, atomicfile.Generational); err != nil {
		t.Fatal(err)
	}
	var ve *VersionError
	if _, err := ReadJSON(p, &v); !errors.As(err, &ve) || ve.Version != 2 {
		t.Fatalf("newer version: %v", err)
	}
}

func TestRuntime(t *testing.T) {
	d := open(t, t.TempDir())
	if err := d.WriteRuntime(Runtime{PID: 42, Listen: "127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	r, err := ReadRuntime(d.Path())
	if err != nil || r.PID != 42 || r.Version != FormatVersion {
		t.Fatalf("%+v, %v", r, err)
	}
	if err := d.RemoveRuntime(); err != nil {
		t.Fatal(err)
	}
	if err := d.RemoveRuntime(); err != nil {
		t.Fatalf("second remove: %v", err)
	}
}

func TestRandomID(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		id := RandomID(12)
		if len(id) != 12 || seen[id] {
			t.Fatalf("id %q (dup %v)", id, seen[id])
		}
		seen[id] = true
	}
}
