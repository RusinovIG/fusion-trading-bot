package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestMain also plays a program that waits to be stopped, says so and cleans up.
func TestMain(m *testing.M) {
	done := os.Getenv("TEST_STOPPED_FILE")
	if done == "" {
		os.Exit(m.Run())
	}
	ctx, stop := untilStopped()
	defer stop()
	fmt.Println("ready")
	<-ctx.Done()
	fmt.Fprintln(os.Stderr, "stopping")
	if err := os.WriteFile(done, nil, 0o600); err != nil {
		os.Exit(1)
	}
}

func TestStop(t *testing.T) {
	for _, c := range []struct {
		name   string
		nohup  bool
		signal syscall.Signal
		clean  bool
	}{
		{"Ctrl+C", false, syscall.SIGINT, true},
		{"terminal closed", false, syscall.SIGHUP, true},
		{"terminal closed with nohup", true, syscall.SIGHUP, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			done := filepath.Join(t.TempDir(), "done")
			cmd := exec.Command(os.Args[0])
			if c.nohup {
				cmd = exec.Command("sh", "-c", `trap "" HUP; exec "$0"`, os.Args[0]) // what nohup does
			}
			cmd.Env = append(os.Environ(), "TEST_STOPPED_FILE="+done)
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			log, err := cmd.StderrPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			if s := bufio.NewScanner(out); !s.Scan() || s.Text() != "ready" {
				t.Fatalf("got %q", s.Text())
			}
			log.Close() // as if tee had been closed too
			if err := cmd.Process.Signal(c.signal); err != nil {
				t.Fatal(err)
			}
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			if !c.clean {
				select {
				case err := <-exited:
					t.Fatalf("stopped: %v", err)
				case <-time.After(300 * time.Millisecond):
				}
				return
			}
			select {
			case err := <-exited:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("still running")
			}
			if _, err := os.Stat(done); err != nil {
				t.Error("did not clean up:", err)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	for _, s := range []string{"", "a-b/c.yaml", "with space", "it's", `$(touch x);"`, "a\nb"} {
		out, err := exec.Command("sh", "-c", "printf %s "+shellQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Errorf("%q became %q, %v", s, out, err)
		}
	}
}
