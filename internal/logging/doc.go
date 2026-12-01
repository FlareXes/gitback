// Package logging writes GitBack's log: one JSON object per line, one file
// per day, meant for machines (a SIEM, a dashboard, a script) rather than for
// people at a terminal.
//
// Every entry comes from a named event in the catalog (catalog.go). An event
// fixes its component, its name and its level, so what can appear in the log
// is a list you can read in one file, and a typo is a compile error instead
// of a surprise in production. Call sites add only what varies: the
// repository concerned, an error, a Cause, extra details.
//
// Entries carry a schema_version. Change the meaning of a field and you bump
// it (the history is in types.go), so old logs stay readable.
//
// A nil *Logger is valid and discards everything, which lets code that may
// run before a log exists (doctor, tests) call Emit without checking.
package logging
