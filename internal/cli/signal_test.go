package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// helperEnv makes the test binary act as a tiny program that runs
// runCancelable with a clean-up that takes far longer than the test waits.
const helperEnv = "GITBACK_TEST_RUN_CANCELABLE"

// TestHelperRunCancelable is not a test: it is the program the test below
// starts. Without helperEnv it does nothing.
func TestHelperRunCancelable(t *testing.T) {
	if os.Getenv(helperEnv) == "" {
		t.Skip("helper process")
	}

	_ = runCancelable(func(ctx context.Context) error {
		fmt.Println("ready")
		<-ctx.Done()
		time.Sleep(20 * time.Second) // a git that is slow to die
		return ctx.Err()
	})
	os.Exit(0)
}

// The first Ctrl+C asks the run to wind down. If that takes long, a second
// one must end the process at once, not be swallowed until the clean-up is
// over.
func TestRunCancelable_secondInterruptQuitsAtOnce(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperRunCancelable$")
	cmd.Env = append(os.Environ(), helperEnv+"=1")

	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	waitFor(t, out, "ready")

	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	msg := waitFor(t, errOut, "[INFO]")
	if !strings.Contains(msg, "Ctrl+C again") {
		t.Errorf("message does not say how to quit at once: %q", msg)
	}
	if strings.Contains(msg, "finishing") {
		t.Errorf("message promises the operation is finished: %q", msg)
	}

	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case err := <-done:
		if err == nil {
			t.Error("process exited normally; the second Ctrl+C should have ended it")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second Ctrl+C was ignored: the process was still running after 5s")
	}
}

// waitFor reads lines from r until one contains want, and returns it.
func waitFor(t *testing.T, r interface{ Read([]byte) (int, error) }, want string) string {
	t.Helper()

	found := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if strings.Contains(sc.Text(), want) {
				found <- sc.Text()
				return
			}
		}
		found <- ""
	}()

	select {
	case line := <-found:
		if line == "" {
			t.Fatalf("output ended before %q appeared", want)
		}
		return line
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %q", want)
		return ""
	}
}
