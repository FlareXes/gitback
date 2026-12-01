// Package cli is GitBack's command line: the cobra commands, their flags,
// and everything printed to the terminal. It is deliberately thin. A command
// does three things: read its flags, call one function in internal/app, and
// print the result.
//
// Nothing here decides how a backup works. If a command needs new behaviour,
// the behaviour goes in app (or an engine below it) and cli only learns to
// ask for it and show it. internal/architecture enforces this: cli may import
// app and little else, and it is the only layer allowed to print.
//
// Output has two channels. progress.go turns the progress lines engines
// report into terminal lines. Reports (health, doctor) are drawn by their own
// functions; --json bypasses those and prints the data as it is.
package cli
