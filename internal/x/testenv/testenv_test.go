package testenv

import (
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

func TestHomeIsIsolated(t *testing.T) {
	home := Home()
	if home == "" {
		t.Fatal("no test home")
	}
	for _, f := range []func() (string, error){os.UserHomeDir, os.UserConfigDir, os.UserCacheDir} {
		d, err := f()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d, home) {
			t.Errorf("%s is outside the test home %s", d, home)
		}
	}
	for _, k := range birdieVars {
		if v, ok := os.LookupEnv(k); ok {
			t.Errorf("%s=%q leaked into the tests", k, v)
		}
	}
}
