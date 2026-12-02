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

// logFileNamePattern matches only gitback's own log filenames, e.g.
// "gitback-2026-09-05-saturday.log" — so pruning never touches
// unrelated files a user might keep in the same directory.
var logFileNamePattern = regexp.MustCompile(`^gitback-(\d{4}-\d{2}-\d{2})-[a-z]+\.log$`)

// dailyLogFileName builds today's log filename from t. Weekday is
// appended lowercase for readability without breaking shell globbing.
func dailyLogFileName(t time.Time) string {
	date := t.Format("2006-01-02")
	weekday := strings.ToLower(t.Format("Monday"))
	return fmt.Sprintf("gitback-%s-%s.log", date, weekday)
}

// CurrentLogFilePath returns the path New would open right now, given
// logDir. Used by doctor to check writability without opening a second
// file handle onto today's log.
func CurrentLogFilePath(logDir string) string {
	return filepath.Join(logDir, dailyLogFileName(time.Now()))
}

// New opens (creating if needed) today's log file under logDir.
//
// Local time decides the filename here, resolved once, at open time —
// not recomputed anywhere else in the Logger. Each gitback command is
// one short-lived process with exactly one Logger for its whole run,
// so a run spanning local midnight keeps writing to the file it
// opened at start; nothing re-checks the date mid-run.
//
// home, when non-empty, is stamped on every entry (see Entry.Home).
// retentionDays prunes old log files in logDir; <= 0 disables pruning.
func New(logDir, home string, minKeep int, retentionDays int) (*Logger, error) {

	// Doctor may call this before EnsureDirs has ever run, so the
	// directory can't be assumed to already exist.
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

	// Best-effort: pruning must never stop gitback from running or
	// from writing today's log, so failures are logged, not returned.
	deleted, unrecognized, pruneErr := pruneOldLogs(logDir, minKeep, retentionDays)

	if pruneErr != nil {
		logger.Emit(Events.LogRetention.PruneFailed, WithError(pruneErr))
	}

	// A file looked like a gitback log by name but its date couldn't
	// be parsed. Surfaced rather than silently ignored forever, so a
	// stray or corrupted filename doesn't just quietly accumulate.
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

// hostname resolves the machine's hostname.
func hostname() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "unknown"
	}
	return name
}

// currentUser resolves the OS username the current process is running.
func currentUser() string {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return "unknown"
	}
	return u.Username
}

// pruneOldLogs removes gitback's own log files older than retentionDays
// retentionDays <= 0 disables pruning entirely (logs kept forever).

// pruneOldLogs removes gitback's own log files older than retentionDays,
// retentionDays <= 0 disables pruning entirely (logs kept forever). But
// always keeps at least minKeep of the most recent files regardless of age.
//
// Returns how many files were deleted, and the names of any files that
// matched gitback's naming pattern but whose date couldn't be parsed
// (kept untouched, but worth surfacing rather than silently ignoring).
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

		// Not one of gitback's dated log files — leave it alone.
		if match == nil {
			continue
		}

		date, err := time.ParseInLocation("2006-01-02", match[1], time.Local)
		if err != nil {
			// Looked like a gitback log by name, but the date portion
			// doesn't parse (e.g. a hand-edited or corrupted name).
			// Flagged, not deleted, and not silently dropped.
			unrecognized = append(unrecognized, entry.Name())
			continue
		}

		log_files = append(log_files, dated{name: entry.Name(), date: date})
	}

	// Newest first, so the first minKeep entries are exactly the ones
	// protected from age-based deletion below.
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

	// A file is kept as long as its date is on or after this day.
	cutoff := truncateToDay(time.Now().AddDate(0, 0, -retentionDays))

	// deleted := 0
	var deleted []string
	var lastErr error

	// Only files beyond the protected newest-N are eligible for
	// deletion at all.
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

// truncateToDay strips the time-of-day component so cutoff comparisons
// are date-only, regardless of what time "now" happens to be.
func truncateToDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}

// Option customizes one Entry beyond what its EventDef fixes.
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

// WithError attaches the raw, free-text message of the underlying
// error. Safe to call with a nil error — it's a no-op in that case, so
// call sites don't need their own nil check first.
func WithError(err error) Option {
	return func(e *Entry) {
		if err != nil {
			e.Error = err.Error()
		}
	}
}

// WithCause classifies the failure into one of the fixed domain.Cause
// categories. Only use when the call site genuinely knows the
// category for certain — never guess.
func WithCause(cause domain.Cause) Option {
	return func(e *Entry) { e.Cause = cause }
}

// WithRemediation overrides this event's default Remediation with more
// specific guidance — typically because the call site has a concrete
// path or value the generic default can't include.
func WithRemediation(text string) Option {
	return func(e *Entry) { e.Remediation = text }
}

// WithDetails attaches structured, event-specific data (counts, name
// lists) that doesn't fit Entry's named fields. Not for narrative text
// — see Entry.Details's doc comment.
func WithDetails(details any) Option {
	return func(e *Entry) { e.Details = details }
}

// Emit writes one log entry for def, applying any opts on top of its
// defaults. def is always one of the values declared in catalog.go —
// there is no way to log an event that isn't declared there.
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

// generateRunID returns a random 4-byte run identifier, hex-encoded
// (8 characters). It correlates every log line from one process.
func generateRunID() string {
	var buf [4]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
