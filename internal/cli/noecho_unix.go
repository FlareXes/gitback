//go:build linux || darwin

package cli

import (
	"syscall"
	"unsafe"
)

// disableEcho turns off echo on the terminal behind fd and returns a function
// that puts it back. isTerminal is false when fd is not a terminal (input is
// piped or redirected), in which case there is nothing to hide.
//
// It uses only the standard library: the three calls golang.org/x/term would
// make, without adding a module to the dependency list.
func disableEcho(fd int) (restore func(), isTerminal bool) {
	var saved syscall.Termios

	if !termios(fd, ioctlGetTermios, &saved) {
		return nil, false
	}

	quiet := saved
	quiet.Lflag &^= syscall.ECHO

	if !termios(fd, ioctlSetTermios, &quiet) {
		return nil, false
	}

	return func() { termios(fd, ioctlSetTermios, &saved) }, true
}

// termios runs one terminal ioctl and reports whether it succeeded.
func termios(fd int, request uintptr, t *syscall.Termios) bool {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), request, uintptr(unsafe.Pointer(t)))
	return errno == 0
}
