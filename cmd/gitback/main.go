package main

import (
	"fmt"
	"os"

	"github.com/flarexes/gitback/internal/cli"
)

// main runs the command line and turns its result into the process exit
// status, which is what cron and systemd act on: 0 for success, 2 for a run
// that finished with failures, 1 for anything else.
//
// The rail (see internal/cli) has usually already shown the error on the
// terminal. ShouldPrintError says whether it still has to be written to
// standard error, which is the case when output goes to a file or a pipe.
func main() {
	err := cli.Execute()

	switch cli.ExitCode(err) {
	case cli.ExitOK:
		// Falls out of main, so the process exits 0.
	case cli.ExitPartial:
		if cli.ShouldPrintError(err) {
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		}
		os.Exit(cli.ExitPartial)
	default:
		if cli.ShouldPrintError(err) {
			fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		}
		os.Exit(cli.ExitError)
	}
}
