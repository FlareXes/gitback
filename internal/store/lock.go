package store

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

// Locker is the run lock: at most one GitBack process works on an
// installation at a time.
type Locker struct {
	path string
}

// NewLocker returns a Locker for the lock file at path. The file is created
// when the lock is first taken.
func NewLocker(path string) *Locker {
	return &Locker{path: path}
}

// Acquire takes the lock without waiting and returns the function that
// releases it. If another process holds it, the error says so.
//
// The lock is a flock on an open file, so the kernel drops it when the
// process exits for any reason. A crashed run cannot leave a stale lock
// behind, and there is no pid file to go out of date.
func (l *Locker) Acquire() (func(), error) {
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}

	// LOCK_NB: fail at once instead of queueing behind a long run.
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()

		// EWOULDBLOCK is the one answer that means "someone else holds it";
		// anything else is a real fault and is reported as one.
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another gitback process is already running (lock %s)", l.path)
		}

		return nil, fmt.Errorf("lock %s: %w", l.path, err)
	}

	// The file stays open until release: closing it is what drops the lock,
	// so it must not be closed or garbage collected earlier.
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}
