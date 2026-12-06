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
// Output is one layout, the rail (rail.go): a header, a block per stage
// hanging off a vertical line, and a closing line with the verdict and the
// exit status. Engines report domain.Events and the rail draws them; the
// reports (health, doctor) use the same rail through their own functions.
// --json bypasses all of it and prints the data as it is.
package cli
