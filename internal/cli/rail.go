package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/version"
	"golang.org/x/term"
)

// The rail is the one layout every command prints in: a header, then one
// block per stage hanging off a vertical line, then a closing line with the
// verdict and the exit status.
//
//	gitback 0.7.0 · run                       2026-12-05 10:02 +01:00
//	│
//	├─ Discover
//	│    75 repositories · 3 gists                                1.8s
//	│
//	├─ Sync
//	│    + owner/new-tool   cloned
//	│    78 mirrors · 1 cloned · 77 unchanged · 0 failed           52s
//	│
//	╰─ OK  backup complete                                 54s · exit 0
//
// The libraries never print. They report domain.Events and the rail turns
// them into these lines, so how output looks is decided in this file and
// nowhere else.

// railWidth is the column the right-hand text (a time, a status) ends at.
const railWidth = 66

// glyphs are the characters the rail is drawn with.
type glyphs struct {
	line, branch, end string
}

var (
	unicodeGlyphs = glyphs{line: "│", branch: "├─", end: "╰─"}
	asciiGlyphs   = glyphs{line: "|", branch: "+-", end: "\\-"}
)

// level is how a status word is coloured.
type level int

const (
	levelPlain level = iota
	levelOK
	levelWarn
	levelBad
)

type rail struct {
	mu  sync.Mutex
	out io.Writer

	command string
	verbose bool

	// tty means output goes to a terminal, so a line may be rewritten in
	// place. color and unicode say what the terminal can show.
	tty     bool
	color   bool
	unicode bool

	now func() time.Time

	startedAt time.Time
	headed    bool // the header has been printed
	closed    bool // the closing line has been printed
	stageOpen bool
	stageAt   time.Time
	live      bool // a transient line is on screen and must be erased
}

// newRail makes a rail that writes to stdout and looks at the environment
// to decide how much to draw: colour only on a terminal and never when
// NO_COLOR is set, the box-drawing characters only in a UTF-8 locale.
func newRail(command string, verbose bool) *rail {

	tty := term.IsTerminal(int(os.Stdout.Fd()))
	dumb := os.Getenv("TERM") == "dumb"

	return &rail{
		out:     os.Stdout,
		command: command,
		verbose: verbose,
		tty:     tty && !dumb,
		color:   tty && !dumb && os.Getenv("NO_COLOR") == "",
		unicode: utf8Locale(),
		now:     time.Now,
	}
}

// utf8Locale reports whether the locale says the terminal speaks UTF-8.
func utf8Locale() bool {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := os.Getenv(name); v != "" {
			v = strings.ToUpper(v)
			return strings.Contains(v, "UTF-8") || strings.Contains(v, "UTF8")
		}
	}
	return false
}

func (r *rail) glyphs() glyphs {
	if r.unicode {
		return unicodeGlyphs
	}
	return asciiGlyphs
}

// ---- styling ----------------------------------------------------------------

func (r *rail) paint(code, s string) string {
	if !r.color || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (r *rail) dim(s string) string  { return r.paint("2", s) }
func (r *rail) bold(s string) string { return r.paint("1", s) }

func (r *rail) status(l level, s string) string {
	switch l {
	case levelOK:
		return r.paint("1;32", s)
	case levelWarn:
		return r.paint("1;33", s)
	case levelBad:
		return r.paint("1;31", s)
	}
	return s
}

// ---- printing ----------------------------------------------------------------

// erase removes the transient line, if one is showing, before anything
// permanent is printed over it.
func (r *rail) erase() {
	if r.live {
		fmt.Fprint(r.out, "\r\x1b[2K")
		r.live = false
	}
}

// printLine prints one finished line.
func (r *rail) printLine(s string) {
	r.erase()
	fmt.Fprintln(r.out, s)
}

// body prints a line hanging off the rail.
func (r *rail) body(s string) {
	r.printLine(r.dim(r.glyphs().line) + "    " + s)
}

// gap prints the rail with nothing on it, separating one block from the next.
func (r *rail) gap() {
	r.printLine(r.dim(r.glyphs().line))
}

// split puts left and right on one line, right ending at railWidth. plain
// strings give the width; styled ones are what is printed.
func split(plainLeft, styledLeft, plainRight, styledRight string) string {
	gap := railWidth - utf8.RuneCountInString(plainLeft) - utf8.RuneCountInString(plainRight)
	if gap < 2 {
		gap = 2
	}
	return styledLeft + strings.Repeat(" ", gap) + styledRight
}

// ---- header and closing line ---------------------------------------------------

// Header prints the first line. It is not printed for output that is not a
// report (--json), which never calls it.
func (r *rail) Header() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.startedAt = r.now()
	r.headed = true

	left := "gitback " + version.Get() + " · " + r.command
	right := r.startedAt.Format("2006-01-02 15:04 -07:00")

	r.printLine(split(left, r.bold(left), right, r.dim(right)))
	r.gap()
}

// Verdict closes the report for a workflow that ended with err (nil for
// success). okText is the closing words for success. It returns err, marked
// as already reported, so the caller can pass it on unchanged.
func (r *rail) Verdict(err error, okText string) error {

	var partial *domain.PartialError

	switch {
	case err == nil:
		r.Close(levelOK, "OK", okText, err)
	case errors.As(err, &partial):
		r.Close(levelWarn, "PARTIAL", partialText(partial), err)
	case domain.IsCancelled(err):
		r.Close(levelWarn, "INTERRUPTED", "stopped before finishing", err)
	default:
		r.Close(levelBad, "FAILED", err.Error(), err)
	}

	return markReported(err)
}

// partialText is the closing words for a partial result: the count of failed
// mirrors when the error carries one, otherwise the error's own text.
func partialText(partial *domain.PartialError) string {
	if partial.Failed > 0 {
		return domain.Count(partial.Failed, "mirror", "mirrors") + " failed; run `gitback health` for details"
	}
	return partial.Error()
}

// markReported marks err as already shown by the rail. nil stays nil.
func markReported(err error) error {
	if err == nil {
		return nil
	}
	return &reportedError{err: err}
}

// Close prints the closing line: a status word, a sentence, and how long it
// took with the exit status. Text beyond its first line is printed below.
func (r *rail) Close(l level, label, text string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return
	}
	r.closed = true

	// A stage that never finished (an error, Ctrl+C) still ends its block.
	if r.stageOpen {
		r.gap()
		r.stageOpen = false
	}

	first, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")

	elapsed := r.now().Sub(r.startedAt)
	right := fmt.Sprintf("%s · exit %d", formatElapsed(elapsed), ExitCode(err))

	plainLeft := r.glyphs().end + " " + label + "  " + first
	styledLeft := r.dim(r.glyphs().end) + " " + r.status(l, label) + "  " + first

	// A sentence too long to share the line with the time and status goes
	// on its own line, and they follow on the next one.
	if utf8.RuneCountInString(plainLeft)+utf8.RuneCountInString(right)+2 > railWidth {
		r.printLine(styledLeft)
		r.printLine(split("", "", right, r.dim(right)))
	} else {
		r.printLine(split(plainLeft, styledLeft, right, r.dim(right)))
	}

	for _, line := range strings.Split(rest, "\n") {
		if strings.TrimSpace(line) != "" {
			r.printLine("   " + r.dim(strings.TrimSpace(line)))
		}
	}
}

// formatElapsed writes a duration for a person: 0.4s, 52s, 3m 04s.
func formatElapsed(d time.Duration) string {

	// Whole seconds from ten seconds up, rounded, so 57.8s reads 58s and not 57s.
	if d >= 10*time.Second {
		d = d.Round(time.Second)
	}

	switch {
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	default:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}

// ---- stages, from events ---------------------------------------------------------

// Handle is the domain.Progress of a workflow. It may be called from several
// goroutines at once (the sync workers), so it takes the lock.
func (r *rail) Handle(e domain.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// A warning before the header (opening the installation) or after the
	// closing line (closing the log) has no stage to hang off.
	if e.Kind == domain.EventWarning && (!r.headed || r.closed) {
		r.printLine(r.status(levelWarn, "!") + " " + e.Text)
		return
	}

	switch e.Kind {

	case domain.EventStageStarted:
		r.openStage(e.Stage)

	case domain.EventStageFinished:
		r.finishStage(e.Text)

	case domain.EventNote:
		r.body(e.Text)

	case domain.EventWarning:
		r.body(r.status(levelWarn, "!") + " " + e.Text)

	case domain.EventWorking:
		r.working(e)

	case domain.EventMirrorChanged:
		r.body(r.changeMark(e.Text) + " " + e.Subject + "  " + r.dim(e.Text))

	case domain.EventMirrorUnchanged:
		if r.verbose {
			r.body(r.dim("= " + e.Subject + "  unchanged"))
		}

	case domain.EventMirrorFailed:
		r.mirrorFailed(e)
	}
}

func (r *rail) openStage(stage domain.Stage) {
	r.stageOpen = true
	r.stageAt = r.now()
	r.printLine(r.dim(r.glyphs().branch) + " " + r.bold(string(stage)))
}

func (r *rail) finishStage(result string) {

	elapsed := formatElapsed(r.now().Sub(r.stageAt))

	r.printLine(split(
		"│    "+result, r.dim(r.glyphs().line)+"    "+result,
		elapsed, r.dim(elapsed),
	))

	r.gap()
	r.stageOpen = false
}

// working shows what is happening now. On a terminal it is one line that the
// next call replaces; elsewhere it is printed only when verbose, since a log
// file full of "syncing 23 of 78" says nothing the closing line does not.
func (r *rail) working(e domain.Event) {

	text := e.Text
	if e.Subject != "" && e.Total > 0 {
		text += "  " + e.Subject
	}

	if r.verbose && !r.tty {
		r.body(r.dim("… " + text))
		return
	}

	if !r.tty {
		return
	}

	// Never wrap: a wrapped line cannot be erased with one \r.
	if max := railWidth - 6; utf8.RuneCountInString(text) > max {
		text = string([]rune(text)[:max-1]) + "…"
	}

	r.erase()
	fmt.Fprint(r.out, r.dim(r.glyphs().line)+"    "+r.dim("… "+text))
	r.live = true
}

func (r *rail) changeMark(change string) string {
	switch change {
	case domain.ChangeCloned:
		return r.status(levelOK, "+")
	case domain.ChangeUpdated:
		return r.status(levelOK, "~")
	}
	return r.status(levelWarn, "!")
}

func (r *rail) mirrorFailed(e domain.Event) {

	a := adviceFor(e.Cause)

	what := a.what
	if what == "" {
		what = "failed"
	}

	r.body(r.status(levelBad, "x") + " " + e.Subject + "  " + r.status(levelBad, what))

	if detail := firstLine(e.Text, 100); detail != "" {
		r.body("  " + r.dim("error") + "  " + detail)
	}
	if a.fix != "" {
		r.body("  " + r.dim("fix") + "    " + a.fix)
	}
}

// firstLine is the first line of s, cut to max characters.
func firstLine(s string, max int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max-1]) + "…"
	}
	return s
}

// ---- sections, for reports --------------------------------------------------------

// Section starts a titled block in a report (health, doctor), with a status
// word on the right. An empty status prints none.
func (r *rail) Section(title string, l level, status string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.stageOpen = true

	left := r.glyphs().branch + " " + title
	styledLeft := r.dim(r.glyphs().branch) + " " + r.bold(title)

	if status == "" {
		r.printLine(styledLeft)
		return
	}

	r.printLine(split(left, styledLeft, status, r.status(l, status)))
}

// Row prints a label and a value inside a section.
func (r *rail) Row(label, value string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.body(fmt.Sprintf("%-16s", label) + " " + value)
}

// Text prints a plain line inside a section.
func (r *rail) Text(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.body(s)
}

// EndSection prints the blank rail line after a section.
func (r *rail) EndSection() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.gap()
	r.stageOpen = false
}

// Mark is a coloured status word to put inside a row.
func (r *rail) Mark(l level, s string) string {
	return r.status(l, s)
}

// Dim is text to put inside a row that should recede.
func (r *rail) Dim(s string) string {
	return r.dim(s)
}

// ---- errors that have been shown -----------------------------------------------------

// reportedError is an error the rail has already printed in its closing line.
type reportedError struct{ err error }

func (e *reportedError) Error() string { return e.err.Error() }
func (e *reportedError) Unwrap() error { return e.err }

// stdoutIsTerminal is replaced in tests.
var stdoutIsTerminal = func() bool { return term.IsTerminal(int(os.Stdout.Fd())) }

// ShouldPrintError reports whether main should also write err to standard
// error. When the rail already showed it on a terminal, printing it again
// would only repeat it. When stdout is a file or a pipe (cron, a log, a
// redirect to /dev/null) the error must still reach stderr, which is where
// those setups look for it.
func ShouldPrintError(err error) bool {
	var reported *reportedError
	if errors.As(err, &reported) {
		return !stdoutIsTerminal()
	}
	return true
}
