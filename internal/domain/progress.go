package domain

import "fmt"

// Stage names a part of a workflow that the person sees as one block of
// output. A command runs one stage (sync) or several (run).
type Stage string

const (
	StageDiscover Stage = "Discover"
	StageSync     Stage = "Sync"
	StageSnapshot Stage = "Snapshot"
)

// EventKind says what an Event is.
type EventKind int

const (
	// EventStageStarted opens a stage. Stage is set.
	EventStageStarted EventKind = iota + 1

	// EventStageFinished closes a stage. Text is its one-line result,
	// e.g. "75 repositories · 3 gists".
	EventStageFinished

	// EventNote is one extra line inside the open stage. Text is set.
	EventNote

	// EventWarning is something the person should see but that did not stop
	// the work. Text is set.
	EventWarning

	// EventWorking says what is happening right now. It is transient: a
	// terminal may show it on one line that the next event replaces, and
	// output that is not a terminal keeps it only when asked to be verbose.
	// Text is set; Done and Total may be too.
	EventWorking

	// EventMirrorChanged says a mirror got new data. Subject is the mirror,
	// Text one of the Change* values.
	EventMirrorChanged

	// EventMirrorUnchanged says a mirror was already current. Subject is set.
	// It is shown only when the person asks for everything.
	EventMirrorUnchanged

	// EventMirrorFailed says a mirror could not be synced. Subject is the
	// mirror, Cause the category when known, Text the error message.
	EventMirrorFailed
)

// What happened to a mirror that changed (Event.Text of EventMirrorChanged).
const (
	ChangeCloned    = "cloned"
	ChangeUpdated   = "updated"
	ChangeRecovered = "recovered from corruption"
)

// Event is one thing a long operation tells the person about. Libraries
// build Events; only the command-line layer decides how they look.
//
// Which fields are set depends on Kind, and each EventKind says which.
// Unset fields are zero values, so a renderer can ignore the ones its Kind
// does not use.
type Event struct {
	Kind EventKind

	// Stage is the stage the event belongs to. Only the stage events set it.
	Stage Stage

	// Subject is the mirror an event is about, as Repo.Key().
	Subject string

	// Text is the line to show, or for EventMirrorChanged the Change* value.
	Text string

	// Cause is the failure category on EventMirrorFailed, when it is known.
	Cause Cause

	// Done and Total are a count for EventWorking ("23 of 78").
	Done, Total int
}

// Progress receives the Events a long operation reports while it works.
// They are for the person at the terminal; they are separate from the log
// (which is for machines) and from results (which are returned).
//
// Libraries never print. They are given a Progress and call it, and the
// command-line layer decides what to do with the events. A nil Progress
// discards them, so a library can always be used without one (in tests, or
// from a program that wants silence).
//
// A Progress may be called from several goroutines at once and must be safe
// for that.
type Progress func(Event)

// Emit reports one event.
func (p Progress) Emit(e Event) {
	if p != nil {
		p(e)
	}
}

// StageStarted opens a stage.
func (p Progress) StageStarted(stage Stage) {
	p.Emit(Event{Kind: EventStageStarted, Stage: stage})
}

// StageFinished closes a stage with its one-line result.
func (p Progress) StageFinished(stage Stage, result string) {
	p.Emit(Event{Kind: EventStageFinished, Stage: stage, Text: result})
}

// Note reports one extra line inside the open stage.
func (p Progress) Note(text string) {
	p.Emit(Event{Kind: EventNote, Text: text})
}

// Warnf reports a warning.
func (p Progress) Warnf(format string, args ...any) {
	p.Emit(Event{Kind: EventWarning, Text: fmt.Sprintf(format, args...)})
}

// Working reports what is happening right now, as text only. An event with a
// count ("23 of 78") is built by hand with Done and Total set, and goes through
// Emit.
func (p Progress) Working(text string) {
	p.Emit(Event{Kind: EventWorking, Text: text})
}

// Form picks the word that agrees with n: one when n is 1, many otherwise.
// It serves the verbs and pronouns that go with a count, which Count cannot:
// Form(n, "is", "are"), Form(n, "it", "them").
func Form(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// Count writes n with the right form of a noun: "1 repository",
// "3 repositories".
func Count(n int, one, many string) string {
	return fmt.Sprintf("%d %s", n, Form(n, one, many))
}
