//go:build linux

package cli

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

// openPTY returns the slave side of a new pseudo-terminal, a real terminal
// device, so the echo switch can be tested without a person at a keyboard.
func openPTY(t *testing.T) *os.File {
	t.Helper()

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	t.Cleanup(func() { master.Close() })

	var unlock int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Skipf("unlockpt: %v", e)
	}

	var n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Skipf("ptsname: %v", e)
	}

	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("open slave: %v", err)
	}
	t.Cleanup(func() { slave.Close() })

	return slave
}

func echoOn(t *testing.T, f *os.File) bool {
	t.Helper()

	var tm syscall.Termios
	if !termios(int(f.Fd()), ioctlGetTermios, &tm) {
		t.Fatal("not a terminal")
	}
	return tm.Lflag&syscall.ECHO != 0
}

func TestDisableEcho_hidesInputAndRestoresIt(t *testing.T) {
	tty := openPTY(t)

	if !echoOn(t, tty) {
		t.Fatal("a new terminal should echo")
	}

	restore, isTerminal := disableEcho(int(tty.Fd()))
	if !isTerminal {
		t.Fatal("a pseudo-terminal is a terminal")
	}
	if echoOn(t, tty) {
		t.Fatal("echo should be off while the token is typed")
	}

	restore()
	if !echoOn(t, tty) {
		t.Fatal("echo must come back on afterwards")
	}
}

func TestDisableEcho_pipeIsNotATerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()

	if _, isTerminal := disableEcho(int(r.Fd())); isTerminal {
		t.Fatal("a pipe has no echo to turn off")
	}
}
