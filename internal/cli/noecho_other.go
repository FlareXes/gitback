//go:build !linux && !darwin

package cli

// disableEcho cannot hide typed input on this platform. Reporting a terminal
// that cannot be silenced makes the caller refuse to prompt rather than echo
// a token.
func disableEcho(fd int) (restore func(), isTerminal bool) {
	return nil, false
}
