package cli

import "fmt"

// printLine is the Progress sink for every command: it writes each line the
// engines report to standard output. The library packages never print; this
// is the one place that turns their progress into terminal output.
func printLine(line string) {
	fmt.Println(line)
}
