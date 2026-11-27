// internal/filesystem/diskfull.go

package filesystem

import (
	"bytes"
	"errors"
	"fmt"
	"syscall"
)

// minWritableBytes is the free space below which a volume is treated as
// full. A volume with a few KB left can't hold a state file, a log line
// or a git object, so for GitBack's purposes it is already full.
const minWritableBytes = 1 << 20 // 1 MiB

// IsDiskFull reports whether err is (or wraps) an out-of-space failure:
// ENOSPC, or EDQUOT when a user quota is exhausted. Both mean the same
// thing to an operator, so both get the same handling.
func IsDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

// FreeBytes returns the space available to unprivileged users on the
// volume holding path.
func FreeBytes(path string) (uint64, error) {

	var st syscall.Statfs_t

	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}

	// Bsize's integer type differs between platforms, hence the casts.
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}

// VolumeFull reports whether the volume holding path has effectively no
// writable space left. An unreadable path is not reported as full.
func VolumeFull(path string) bool {

	free, err := FreeBytes(path)

	return err == nil && free < minWritableBytes
}

// ExecDiskFull upgrades the error of a failed external command (tar,
// zstd, git) to a disk-full error when the evidence says that is why it
// failed. An exec error carries only an exit code, so there is no errno
// to inspect; instead this looks for the C library's message and, because
// that text is localised, also checks the volume itself.
//
// The original error stays in the chain, so callers lose no detail.
func ExecDiskFull(err error, output []byte, dir string) error {

	if err == nil || IsDiskFull(err) {
		return err
	}

	if bytes.Contains(bytes.ToLower(output), []byte("no space left on device")) ||
		VolumeFull(dir) {

		return fmt.Errorf("%w: %w", err, syscall.ENOSPC)
	}

	return err
}
