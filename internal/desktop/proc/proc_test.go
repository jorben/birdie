package proc

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("BIRDIE_PROC_CHILD") == "hello" {
		os.Stdout.WriteString("hello from child\n")
		os.Exit(0)
	}
	if os.Getenv("BIRDIE_PROC_CHILD") == "sleep" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCommandOutput(t *testing.T) {
	cmd := Command(os.Args[0])
	cmd.Env = append(os.Environ(), "BIRDIE_PROC_CHILD=hello")
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "hello from child") {
		t.Fatalf("%q %v", out, err)
	}
}

// ctx 结束时进程被杀，不会一直等下去。
func TestCommandContextCancels(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), "BIRDIE_PROC_CHILD=sleep")
	start := time.Now()
	err := cmd.Run()
	if _, ok := err.(*exec.ExitError); !ok && err == nil {
		t.Fatalf("not killed: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}
