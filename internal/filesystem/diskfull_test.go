package filesystem

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

func TestIsDiskFull(t *testing.T) {

	// The shape AtomicWriteFile and the JSON/inventory writers produce:
	// an *os.PathError wrapped by one or more %w layers.
	wrapped := fmt.Errorf("write inventory file: %w",
		&os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC})

	if !IsDiskFull(wrapped) {
		t.Error("wrapped ENOSPC not recognised")
	}

	if !IsDiskFull(fmt.Errorf("w: %w", syscall.EDQUOT)) {
		t.Error("EDQUOT not recognised")
	}

	if IsDiskFull(os.ErrNotExist) {
		t.Error("unrelated error recognised as disk full")
	}
}

func TestExecDiskFull(t *testing.T) {

	dir := t.TempDir()
	cause := errors.New("exit status 2")

	t.Run("recognises the tool's own message", func(t *testing.T) {
		got := ExecDiskFull(cause, []byte("tar: x: Wrote only 2048 of 10240 bytes\nNo space left on device"), dir)

		if !IsDiskFull(got) {
			t.Error("expected disk-full classification")
		}
		if !errors.Is(got, cause) {
			t.Error("original error was lost")
		}
	})

	t.Run("leaves unrelated failures alone", func(t *testing.T) {
		got := ExecDiskFull(cause, []byte("fatal: repository not found"), dir)

		if IsDiskFull(got) {
			t.Error("unrelated failure classified as disk full")
		}
	})

	t.Run("nil stays nil", func(t *testing.T) {
		if ExecDiskFull(nil, nil, dir) != nil {
			t.Error("nil error changed")
		}
	})
}
