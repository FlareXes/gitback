package main

import (
	"fmt"
	"os"

	"github.com/flarexes/gitback/internal/cli"
)

func main() {
	err := cli.Execute()

	switch cli.ExitCode(err) {
	case cli.ExitOK:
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
