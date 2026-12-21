package logging

import "github.com/flarexes/gitback/internal/domain"

// schemaVersion identifies the layout of an Entry. It goes up when a field is
// added, removed or changes meaning in a way a consumer of the log (a SIEM, a
// dashboard, a script) needs to know about, and every entry carries it, so a
// file written by an older version is still read correctly. Adding an event
// does not change it. The table lists what each version changed.
//
//	1  the original format. "repo" held only the last path segment, so two
//	   owners' same-named repositories were indistinguishable.
//	2  "repo" holds domain.Repo.Key(): "owner/name" for a repository,
//	   "gist/<id>" for a gist. No other field changed.
//	3  the event github.inventory_loaded, which was logged when discovery
//	   wrote an inventory, is now inventory.written. Its details did not
//	   change. Several events were added (run.started, mirror.fsck_skipped,
//	   snapshot.archive_tested, ...) and some gained details; those need no
//	   bump on their own.
const schemaVersion = 3

// Level is an event's severity, written to the log as the text below.
//
// Info is normal operation. Warn is something to look at that does not
// stop the work, such as a retry or an interrupted run. Error is an operation
// that failed. Critical is reserved for a mirror found corrupt and for
// recovery of one failing, where data is at stake.
type Level string

const (
	Info     Level = "INFO"
	Warn     Level = "WARN"
	Error    Level = "ERROR"
	Critical Level = "CRITICAL"
)

// Component names the part of GitBack an event belongs to. It is the first
// half of an entry's event name ("mirror.clone_failed") and what a log query
// filters on. They are constants and not free text, so a typo in catalog.go
// is a compile error and not a wrong value in every consumer's data.
const (
	ComponentConfig       = "config"
	ComponentGitHub       = "github"
	ComponentInventory    = "inventory"
	ComponentMirror       = "mirror"
	ComponentSync         = "sync"
	ComponentSnapshot     = "snapshot"
	ComponentRun          = "run"
	ComponentLock         = "lock"
	ComponentHealth       = "health"
	ComponentFilesystem   = "filesystem"
	ComponentDoctor       = "doctor"
	ComponentLogRetention = "log_retention"
)

// EventDef declares one kind of log entry: what it is called, how severe it
// is, what it says and how to fix it. Everything here is fixed per event, not
// per call, so the same event always reads the same in the log. The rules for
// adding one are at the top of catalog.go.
type EventDef struct {
	// Component groups this event for filtering (e.g. a SIEM query
	// for "mirror.*"). Always one of the Component* constants above.
	Component string

	// Code identifies this event within Component, e.g. "clone_failed".
	// Combined as "<component>.<code>" for the entry's Event field.
	Code string

	// Level is this event's severity, fixed here rather than chosen
	// per call site — so the same conceptual event is never logged at
	// inconsistent severities in different places.
	Level Level

	// Message is a fixed, human-readable summary of what happened —
	// the "what". Never overridden per call site; variable context
	// (which repo, which path) belongs in Repo/Details, not Message.
	Message string

	// Remediation is the default "how to fix it" guidance, shown
	// directly in the log entry so a reader never has to cross-
	// reference a separate runbook. Required for Warn/Error/Critical
	// events with a knowable fix; empty is correct for Info events.
	// A call site may override this with WithRemediation when it has
	// more specific guidance (e.g. a concrete file path).
	Remediation string
}

// Entry is one log line, written as one JSON object. Everything up to Message
// is on every entry, and the fields after it appear only when they apply.
//
// The order of the fields is the order of the JSON keys, because the encoder
// writes them in declaration order. Keep it stable: it makes every line read
// the same way when scanned by eye, and some tools read by position. Adding a
// field is safe; reordering them is not.
type Entry struct {
	// --- Envelope: present on every entry, always ---

	SchemaVersion int    `json:"schema_version"`
	Timestamp     string `json:"ts"`
	Level         Level  `json:"level"`
	RunID         string `json:"run_id"`
	Host          string `json:"host"`
	User          string `json:"user"`

	// Home is the --home directory of a relocated instance. Omitted for
	// the default paths, so its entries are unchanged.
	Home string `json:"home,omitempty"`

	Component string `json:"component"`
	Event     string `json:"event"`
	Message   string `json:"message"`

	// --- Context: populated when relevant ---

	// Repo names the specific repository or gist this entry concerns,
	// as domain.Repo.Key(): "owner/name" or "gist/<id>". Empty for entries
	// that aren't about one specific mirror (e.g. a run-level summary).
	Repo string `json:"repo,omitempty"`

	DurationMS int64 `json:"duration_ms,omitempty"`

	// --- Diagnosis: the "why" and "how to fix" ---

	Cause domain.Cause `json:"cause,omitempty"`

	// Error is the raw, free-text message from whatever underlying
	// operation failed — supplementary detail for deeper analysis.
	// Cause is what SIEM rules should match against, not this.
	Error string `json:"error,omitempty"`

	Remediation string `json:"remediation,omitempty"`

	// --- Escape hatch ---

	// Details carries structured, event-specific data that doesn't fit
	// the fields above — counts, name lists, rate-limit numbers. Not a
	// place for narrative text: a sentence that belongs here probably
	// belongs in this event's Message or Remediation instead.
	Details any `json:"details,omitempty"`
}
