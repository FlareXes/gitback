// Package health looks at an installation and says how it is doing: how many
// repositories and gists are healthy, failed or interrupted, how many
// mirrors are quarantined or orphaned, what snapshots exist, how full the
// disks are, and what to do about any of it.
//
// Generate returns a HealthReport and prints nothing. The command line draws
// it as text, or as JSON with --json, and app writes it to the log. The same
// report therefore reads the same everywhere.
//
// health reads state from disk; it does not repair anything.
package health
