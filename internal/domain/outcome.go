package domain

import (
	"context"
	"errors"
)

// Cause is a small, fixed taxonomy of failure categories. Unlike Error
// (the raw, free-text message from whatever failed), Cause is
// machine-parseable and stable across versions and locales — this is
// what a SIEM rule or an AI triage pipeline should key off, not
// string-matching Error text.
//
// Only set Cause when a call site genuinely knows the category for
// certain. Leaving it empty is correct when the failure hasn't been
// classified — never guess.
type Cause string

const (
	CauseAuthFailure      Cause = "auth_failure"
	CauseNetworkError     Cause = "network_error"
	CausePermissionDenied Cause = "permission_denied"
	CauseDiskFull         Cause = "disk_full"
	CauseCorruption       Cause = "corruption"
	CauseNotFound         Cause = "not_found"
	CauseAlreadyExists    Cause = "already_exists"
	CauseTimeout          Cause = "timeout"
	CauseCancelled        Cause = "cancelled"
	CauseConfigInvalid    Cause = "config_invalid"
	CauseLockHeld         Cause = "lock_held"
	CauseChecksumMismatch Cause = "checksum_mismatch"
)

// Outcome records how syncing one repo's mirror went. The list of Outcomes
// from the last sync is what mirrors.json holds and what `gitback health`
// reads back.
//
// Cause and Error are only meaningful when LastSuccess is false; both are
// empty for a successful sync. Cause == CauseCancelled specifically means
// the sync was deliberately interrupted (Ctrl+C, systemd stop): the mirror
// isn't broken, the sync just didn't finish. Health relies on exactly this
// distinction to avoid reporting a false "warning" after an ordinary
// interruption.
type Outcome struct {
	// Key is the repo's Repo.Key(): "owner/name" or "gist/<id>". The JSON
	// name stays "name" so mirrors.json keeps its shape.
	Key         string `json:"name"`
	LastSuccess bool   `json:"last_success"`

	Cause Cause  `json:"cause,omitempty"`
	Error string `json:"error,omitempty"`

	// Kind says whether this was a repository or a gist. It lets one pool
	// of workers sync both and the results be sorted afterwards. It is not
	// saved: mirrors.json already keeps repositories and gists in separate
	// lists, and its shape does not change.
	Kind Kind `json:"-"`
}

// PartialError says an operation ran to the end but not everything in it
// worked: some mirrors failed to sync, a snapshot was made without all
// mirrors healthy, or health found problems. It is not a crash. The command
// line turns it into exit status 2, so a scheduler can tell "degraded" from
// "broken" (status 1).
type PartialError struct {
	// Summary is the whole message, e.g. "sync finished: 3 mirrors failed".
	Summary string

	// Failed is how many mirrors failed, when the operation knows. The
	// command line uses it for its closing line instead of counting again.
	Failed int
}

func (e *PartialError) Error() string { return e.Summary }

// IsCancelled reports whether err is (or wraps) a context cancellation or
// timeout, as opposed to a genuine failure. Interrupted work is recorded as
// CauseCancelled rather than as a fault.
func IsCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
