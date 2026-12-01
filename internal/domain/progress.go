package domain

import "fmt"

// Progress receives the human-readable lines a long operation reports while
// it works ("[REPO] alice/utils", "[2/5] Creating archive", a summary).
// These are for the person at the terminal; they are separate from the log
// (which is for machines) and from results (which are returned).
//
// Libraries never print. They are given a Progress and call it, and the
// command-line layer decides what to do with the lines. A nil Progress
// discards them, so a library can always be used without one (in tests, or
// from a program that wants silence).
//
// A line has no trailing newline. An empty line is a blank line.
type Progress func(line string)

// Line reports one line.
func (p Progress) Line(line string) {
	if p != nil {
		p(line)
	}
}

// Linef reports one formatted line.
func (p Progress) Linef(format string, args ...any) {
	if p != nil {
		p(fmt.Sprintf(format, args...))
	}
}
