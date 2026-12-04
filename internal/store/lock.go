package store

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

type Locker struct {
	path string
}

func NewLocker(path string) *Locker {
	return &Locker{path: path}
}

// The lock is held via flock, so it's automatically released by
// the kernel if the process dies or the file descriptor is
// closed — a crashed gitback process can never leave a stale lock behind.
func (l *Locker) Acquire() (func(), error) {
	file, err := os.OpenFile(l.path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()

		// EWOULDBLOCK is the one answer that means "someone else holds it";
		// anything else is a real fault and says so.
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("another gitback process is already running (lock %s)", l.path)
		}

		return nil, fmt.Errorf("lock %s: %w", l.path, err)
	}

	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
	}, nil
}
