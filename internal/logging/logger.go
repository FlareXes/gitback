package logging

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/flarexes/gitback/internal/domain"
)

// Logger writes the entries of one command run to that day's log file. Each
// command makes exactly one and closes it at the end. runID, host, user and
// home are fixed when the logger opens and stamped on every entry, so a
// reader can group the lines of one run and tell machines apart when logs
// from several are collected in one place.
//
// Emit may be called from several goroutines (the sync workers log), and mu
// serialises the writes so lines never interleave. A nil *Logger is valid and
// discards everything.
type Logger struct {
	runID string
	host  string
	user  string
	home  string

	encoder *json.Encoder
	file    *os.File

	// writeErr is the first error from writing a log line, and writeFailures
	// counts them all. A log that cannot be written must not stop a backup,
	// but it must not go unnoticed either: see WriteFailures.
	writeErr      error
	writeFailures int

	mu sync.Mutex
}

// logFileNamePattern matches only gitback's own log file names, such as
// "gitback-2026-09-05-saturday.log", so pruning never touches other files a
// person keeps in the same directory. The weekday part is matched loosely
// and never read; the date is the only part that counts.
//
// A name can match this and still hold an impossible date (month 13), which
// pruneOldLogs reports instead of deleting.
var logFileNamePattern = regexp.MustCompile(`^gitback-(\d{4}-\d{2}-\d{2})-[a-z]+\.log$`)

// dailyLogFileName builds the log file name for the day of t, in the form
// "gitback-2026-09-05-saturday.log". The weekday is only there for people
// browsing the directory; it is lower case, with no spaces, so a shell glob
// can match it.
func dailyLogFileName(t time.Time) string {
	date := t.Format("2006-01-02")
	weekday := strings.ToLower(t.Format("Monday"))
	return fmt.Sprintf("gitback-%s-%s.log", date, weekday)
}

// CurrentLogFilePath returns the path New would open right now for logDir,
// without opening it. Doctor uses it to check that today's log can be
// written without holding a second handle on the same file.
func CurrentLogFilePath(logDir string) string {
	return filepath.Join(logDir, dailyLogFileName(time.Now()))
}

// New opens today's log file under logDir for appending, creating the
// directory and the file if needed, and prunes old logs.
//
// The file is named by the local date at the moment of opening, and nothing
// checks the date again. A command is one short-lived process with one Logger,
// so a run that crosses midnight keeps writing to the file it started with,
// and all of one run's entries stay together. Several runs on one day append
// to the same file, which is why entries carry a run_id.
//
// home, when not empty, is stamped on every entry (see Entry.Home). Pruning
// removes logs older than retentionDays but always keeps the newest minKeep
// (see pruneOldLogs); a retentionDays of 0 or less turns it off. Pruning
// happens after the file is open, and its outcome is logged as entries in the
// new file: a failure there is recorded and never stops the command.
//
// An error is returned only when the directory or file cannot be opened;
// app.Open passes it on, so the command does not run without a log.
func New(logDir, home string, minKeep int, retentionDays int) (*Logger, error) {

	// Doctor calls this before the installation's directories are made, so
	// the directory may not exist yet.
	if err := os.MkdirAll(logDir, 0700); err != nil {
		return nil, fmt.Errorf("create log directory: %w", err)
	}

	logFilePath := filepath.Join(logDir, dailyLogFileName(time.Now()))

	file, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("open log file: %w", err)
	}

	logger := &Logger{
		runID:   generateRunID(),
		host:    hostname(),
		user:    currentUser(),
		home:    home,
		encoder: json.NewEncoder(file),
		file:    file,
	}

	// Pruning is best effort: it must not stop a backup, so its failure
	// becomes a log entry and is not returned.
	// The three outcomes below can all happen in one pass: a partial failure
	// (some files removed, one not) reports the failure and the removals.
	deleted, unrecognized, pruneErr := pruneOldLogs(logDir, minKeep, retentionDays)

	if pruneErr != nil {
		logger.Emit(Events.LogRetention.PruneFailed, WithError(pruneErr))
	}

	// Named like a gitback log but with an unreadable date. While pruning is
	// on, it is reported on every run until someone looks at it, because
	// pruning cannot judge its age and never removes it.
	if len(unrecognized) > 0 {
		logger.Emit(Events.LogRetention.UnrecognizedFile, WithDetails(map[string]any{
			"minKeep":       minKeep,
			"retentionDays": retentionDays,
			"count":         len(unrecognized),
			"files":         unrecognized,
		}))
	}

	if len(deleted) > 0 {
		logger.Emit(Events.LogRetention.Pruned, WithDetails(map[string]any{
			"minKeep":       minKeep,
			"retentionDays": retentionDays,
			"count":         len(deleted),
			"files":         deleted,
		}))
	}

	return logger, nil
}

// hostname returns the machine's name for the host field, or "unknown" when
// the system cannot say, so the field is never empty.
func hostname() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}

// currentUser returns the name of the user running the process, for the user
// field, or "unknown" when it cannot be resolved (a container with no passwd
// entry for the user ID, for one).
func currentUser() string {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return "unknown"
	}
	return u.Username
}

// pruneOldLogs deletes gitback's own log files that are older than
// retentionDays, and returns the names it deleted, the names it could not
// judge, and the last error if any delete failed.
//
// How it decides:
//  1. Only files matching logFileNamePattern are considered. Everything else
//     in the directory is left alone.
//  2. A file whose name matches but whose date does not parse is not touched,
//     and its name is returned as unrecognised.
//  3. The files are ordered newest first, and the newest minKeep are
//     protected, whatever their age, so a machine that stops running keeps
//     its most recent logs.
//  4. Of the rest, a file is deleted when its date is before today minus
//     retentionDays. The age is the date in the name, not the file's
//     modification time, and it is counted in whole days in local time.
//
// A retentionDays of 0 or less turns pruning off and returns at once. One
// failed delete does not stop the others; only the last such error is
// returned.
func pruneOldLogs(logDir string, minKeep int, retentionDays int) ([]string, []string, error) {

	if retentionDays <= 0 {
		return nil, nil, nil
	}

	entries, err := os.ReadDir(logDir)
	if err != nil {
		return nil, nil, fmt.Errorf("read log directory: %w", err)
	}

	type dated struct {
		name string
		date time.Time
	}

	var log_files []dated
	var unrecognized []string

	for _, entry := range entries {

		if entry.IsDir() {
			continue
		}

		match := logFileNamePattern.FindStringSubmatch(entry.Name())

		// Not a gitback log file name: not ours to touch.
		if match == nil {
			continue
		}

		date, err := time.ParseInLocation("2006-01-02", match[1], time.Local)
		if err != nil {
			// The name fits but the date does not (a hand-edited or damaged
			// name). Report it, do not guess at its age and do not delete it.
			unrecognized = append(unrecognized, entry.Name())
			continue
		}

		log_files = append(log_files, dated{name: entry.Name(), date: date})
	}

	// Newest first, so the first minKeep entries are exactly the protected
	// ones.
	sort.Slice(log_files, func(i, j int) bool {
		return log_files[i].date.After(log_files[j].date)
	})

	if minKeep < 0 {
		minKeep = 0
	}

	protected := minKeep
	if protected > len(log_files) {
		protected = len(log_files)
	}

	// A file is kept while its date is on or after this day, so with
	// retentionDays of 7 the last seven days and today survive.
	cutoff := truncateToDay(time.Now().AddDate(0, 0, -retentionDays))

	var deleted []string
	var lastErr error

	// Only the files after the protected ones can be deleted.
	for _, f := range log_files[protected:] {

		if !f.date.Before(cutoff) {
			continue
		}

		if err := os.Remove(filepath.Join(logDir, f.name)); err != nil {
			lastErr = err
			continue
		}

		deleted = append(deleted, f.name)
	}

	return deleted, unrecognized, lastErr
}

// truncateToDay returns midnight at the start of t's day, in t's own zone.
// File dates have no time of day, so comparing them with a cutoff that does
// would make a file's survival depend on the hour the command ran.
func truncateToDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

// Close closes the log file. It is safe on a nil Logger and on one that was
// never opened. The entries are written as they are emitted (the encoder is
// not buffered), so nothing is lost if Close is never reached.
func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}

// Option customizes one Entry beyond what its EventDef fixes. A call site
// passes only what varies (the repository, the error, a cause); the
// component, event, message, level and default remediation come from the
// event itself.
type Option func(*Entry)

// WithRepo sets the repository or gist this entry concerns. The log always
// holds its Key ("owner/name" or "gist/<id>"), so the same repository reads
// the same in every entry.
func WithRepo(r domain.Repo) Option {
	return func(e *Entry) { e.Repo = r.Key() }
}

// WithDuration records how long the described operation took.
func WithDuration(d time.Duration) Option {
	return func(e *Entry) { e.DurationMS = d.Milliseconds() }
}

// WithError attaches the text of the underlying error. Rules should match on
// Cause, not on this text, which is for a person reading the entry. A nil
// error adds nothing, so call sites do not need their own check.
func WithError(err error) Option {
	return func(e *Entry) {
		if err != nil {
			e.Error = err.Error()
		}
	}
}

// WithCause classifies the failure as one of the fixed domain.Cause values,
// which is the field that log rules should match. Pass it only when the call
// site knows the category; a wrong cause is worse than none.
func WithCause(cause domain.Cause) Option {
	return func(e *Entry) { e.Cause = cause }
}

// WithRemediation replaces the event's default remediation, for when the
// call site can be more specific than the catalog can, such as naming the
// exact path to look at.
func WithRemediation(text string) Option {
	return func(e *Entry) { e.Remediation = text }
}

// WithDetails attaches structured data that has no field of its own, such as
// counts or name lists. It is written as JSON, so use a map or a struct with
// json tags. Do not put sentences here; see Entry.Details.
func WithDetails(details any) Option {
	return func(e *Entry) { e.Details = details }
}

// Emit writes one log entry for def, with any opts applied over its defaults.
//
// The entry gets the schema version, the current time, the run's identity
// and the event's own fields, then each option in order (a later option
// overrides an earlier one). It is written as one JSON line. A write that
// fails is counted and remembered, not returned: logging must not stop a
// backup. WriteFailures reports them afterwards.
//
// def is meant to be a value from the Events catalog; nothing else declares
// events, which keeps the list of possible log lines in one file.
func (l *Logger) Emit(def EventDef, opts ...Option) {

	if l == nil {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	entry := Entry{
		SchemaVersion: schemaVersion,
		Timestamp:     domain.Wall(time.Now()),
		Level:         def.Level,
		RunID:         l.runID,
		Host:          l.host,
		User:          l.user,
		Home:          l.home,
		Component:     def.Component,
		Event:         def.Component + "." + def.Code,
		Message:       def.Message,
		Remediation:   def.Remediation,
	}

	for _, opt := range opts {
		opt(&entry)
	}

	if err := l.encoder.Encode(entry); err != nil {
		if l.writeErr == nil {
			l.writeErr = err
		}
		l.writeFailures++
	}
}

// WriteFailures reports how many log lines could not be written (a full disk,
// a removed directory) and the first error. The backup carries on regardless;
// whoever closes the logger is expected to tell the person, since the log
// cannot.
func (l *Logger) WriteFailures() (count int, first error) {
	if l == nil {
		return 0, nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	return l.writeFailures, l.writeErr
}

// generateRunID returns a random 8-character hex ID that every entry of one
// process carries, so its lines can be picked out of a day's file that holds
// several runs. It is short on purpose, to stay readable in a line, and is
// not meant to be unique across machines; host is stamped for that.
func generateRunID() string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
