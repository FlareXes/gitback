package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/health"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) Now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 5, 10, 2, 0, 0, time.FixedZone("", 3600))}
}

// testRail is a rail writing to a buffer: no colour, UTF-8 glyphs, not a
// terminal, with a clock the test controls.
func testRail(command string, verbose bool, clock *fakeClock) (*rail, *bytes.Buffer) {
	var buf bytes.Buffer
	return &rail{out: &buf, command: command, verbose: verbose, unicode: true, now: clock.Now}, &buf
}

func started(stage domain.Stage) domain.Event {
	return domain.Event{Kind: domain.EventStageStarted, Stage: stage}
}

func finished(text string) domain.Event {
	return domain.Event{Kind: domain.EventStageFinished, Text: text}
}

// The whole successful run, exactly as it prints.
func TestRail_successfulRun(t *testing.T) {

	clock := newClock()
	r, buf := testRail("run", false, clock)

	r.Header()

	r.Handle(started(domain.StageDiscover))
	r.Handle(domain.Event{Kind: domain.EventWorking, Text: "fetching repositories, page 1"})
	clock.advance(1800 * time.Millisecond)
	r.Handle(finished("75 repositories · 3 gists"))

	r.Handle(started(domain.StageSync))
	r.Handle(domain.Event{Kind: domain.EventMirrorChanged, Subject: "owner/new-tool", Text: domain.ChangeCloned})
	r.Handle(domain.Event{Kind: domain.EventMirrorUnchanged, Subject: "owner/quiet"})
	clock.advance(52 * time.Second)
	r.Handle(finished("78 mirrors · 1 cloned · 77 unchanged · 0 failed"))

	r.Handle(started(domain.StageSnapshot))
	clock.advance(4 * time.Second)
	r.Handle(finished("214.3 MiB · verified"))

	if err := r.Verdict(nil, "backup complete"); err != nil {
		t.Fatal(err)
	}

	got := buf.String()

	for _, want := range []string{
		"gitback ",
		"· run",
		"2026-12-05 10:02 +01:00",
		"├─ Discover\n",
		"│    75 repositories · 3 gists",
		"1.8s\n",
		"├─ Sync\n",
		"│    + owner/new-tool  cloned\n",
		"│    78 mirrors · 1 cloned · 77 unchanged · 0 failed",
		"52s\n",
		"├─ Snapshot\n",
		"│    214.3 MiB · verified",
		"╰─ OK  backup complete",
		"58s · exit 0\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output should contain %q\n%s", want, got)
		}
	}

	// Quiet by default: an unchanged mirror gets no line, and the transient
	// "working" text never reaches output that is not a terminal.
	for _, absent := range []string{"owner/quiet", "fetching repositories"} {
		if strings.Contains(got, absent) {
			t.Errorf("output should not contain %q\n%s", absent, got)
		}
	}

	// Each block ends with a blank rail line, so stages are visibly apart.
	if strings.Count(got, "│\n") < 4 {
		t.Errorf("stages should be separated by blank rail lines\n%s", got)
	}
}

func TestRail_verboseShowsEveryMirror(t *testing.T) {

	clock := newClock()
	r, buf := testRail("sync", true, clock)

	r.Header()
	r.Handle(started(domain.StageSync))
	r.Handle(domain.Event{Kind: domain.EventMirrorUnchanged, Subject: "owner/quiet"})
	r.Handle(domain.Event{Kind: domain.EventWorking, Text: "syncing 1 of 1"})

	got := buf.String()

	if !strings.Contains(got, "= owner/quiet  unchanged") {
		t.Errorf("verbose should list unchanged mirrors\n%s", got)
	}
	if !strings.Contains(got, "… syncing 1 of 1") {
		t.Errorf("verbose should keep working lines when not a terminal\n%s", got)
	}
}

// A failed mirror says what happened, the raw error, and what to do.
func TestRail_failedMirrorHasCauseAndFix(t *testing.T) {

	clock := newClock()
	r, buf := testRail("sync", false, clock)

	r.Header()
	r.Handle(started(domain.StageSync))
	r.Handle(domain.Event{
		Kind: domain.EventMirrorFailed, Subject: "owner/big-repo",
		Cause: domain.CauseTimeout, Text: "git clone: timed out after 3m0s\nsecond line",
	})
	r.Handle(domain.Event{Kind: domain.EventMirrorFailed, Subject: "owner/odd", Text: "something unexpected"})
	r.Handle(finished("2 mirrors · 0 cloned · 0 unchanged · 2 failed"))

	err := r.Verdict(&domain.PartialError{Summary: "sync finished but 2 mirrors failed; a very long sentence", Failed: 2}, "")

	got := buf.String()

	for _, want := range []string{
		"x owner/big-repo  git ran out of time\n",
		"│      error  git clone: timed out after 3m0s\n",
		"│      fix    raise sync.git_timeout_minutes, or set it to 0 for no limit\n",
		"x owner/odd  failed\n",
		"│      error  something unexpected\n",
		// The rail counted two failures and says so, rather than repeating
		// the long error text.
		"╰─ PARTIAL  2 mirrors failed; run `gitback health` for details",
		"exit 2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output should contain %q\n%s", want, got)
		}
	}

	if strings.Contains(got, "second line") {
		t.Errorf("only the first line of an error belongs on the rail\n%s", got)
	}

	if ExitCode(err) != ExitPartial {
		t.Errorf("the verdict changed the exit status to %d", ExitCode(err))
	}
}

func TestRail_failureAndInterruption(t *testing.T) {

	t.Run("failure shows the error and exit 1", func(t *testing.T) {
		clock := newClock()
		r, buf := testRail("sync", false, clock)
		r.Header()
		r.Handle(started(domain.StageSync))

		err := r.Verdict(errors.New("inventory not found: run `gitback discover` first"), "")

		got := buf.String()
		if !strings.Contains(got, "╰─ FAILED  inventory not found: run `gitback discover` first") || !strings.Contains(got, "exit 1") {
			t.Errorf("unexpected closing line\n%s", got)
		}
		if ExitCode(err) != ExitError {
			t.Errorf("exit code = %d", ExitCode(err))
		}
	})

	t.Run("cancellation is an interruption", func(t *testing.T) {
		clock := newClock()
		r, buf := testRail("run", false, clock)
		r.Header()

		_ = r.Verdict(context.Canceled, "")

		if !strings.Contains(buf.String(), "╰─ INTERRUPTED") {
			t.Errorf("unexpected closing line\n%s", buf.String())
		}
	})

	t.Run("a long error goes on its own line, the status after it", func(t *testing.T) {
		clock := newClock()
		r, buf := testRail("run", false, clock)
		r.Header()

		_ = r.Verdict(errors.New(strings.Repeat("very long error text ", 5)), "")

		lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
		last := lines[len(lines)-1]
		if !strings.HasSuffix(last, "0.0s · exit 1") || strings.Contains(last, "error") {
			t.Errorf("status should follow on its own line, got %q", last)
		}
	})
}

func TestRail_warningsHaveNoStageBeforeHeaderOrAfterClose(t *testing.T) {

	clock := newClock()
	r, buf := testRail("run", false, clock)

	r.Handle(domain.Event{Kind: domain.EventWarning, Text: "before the header"})
	r.Header()
	r.Handle(started(domain.StageSync))
	r.Handle(domain.Event{Kind: domain.EventWarning, Text: "inside the stage"})
	_ = r.Verdict(nil, "ok")
	r.Handle(domain.Event{Kind: domain.EventWarning, Text: "after the end"})

	got := buf.String()

	for _, want := range []string{"! before the header\n", "│    ! inside the stage\n", "! after the end\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("output should contain %q\n%s", want, got)
		}
	}
}

// On a terminal the "working" text is one line that is erased before
// anything permanent is printed.
func TestRail_transientLineIsErased(t *testing.T) {

	clock := newClock()
	r, buf := testRail("sync", false, clock)
	r.tty = true

	r.Header()
	r.Handle(started(domain.StageSync))
	r.Handle(domain.Event{Kind: domain.EventWorking, Text: "syncing 1 of 3", Subject: "owner/a", Total: 3})
	r.Handle(domain.Event{Kind: domain.EventWorking, Text: "syncing 2 of 3", Subject: "owner/b", Total: 3})
	r.Handle(domain.Event{Kind: domain.EventMirrorChanged, Subject: "owner/b", Text: domain.ChangeUpdated})

	got := buf.String()

	if !strings.Contains(got, "… syncing 2 of 3  owner/b") {
		t.Errorf("the transient line should show the latest progress\n%q", got)
	}

	// The permanent line must come right after an erase.
	i := strings.Index(got, "~ owner/b")
	if i < 0 || !strings.HasSuffix(got[:i], "\r\x1b[2K│    ") {
		t.Errorf("the transient line should be erased before the next line\n%q", got)
	}
}

func TestRail_colourOnlyWhenAsked(t *testing.T) {

	clock := newClock()
	r, buf := testRail("sync", false, clock)

	r.Header()
	_ = r.Verdict(nil, "ok")
	if strings.Contains(buf.String(), "\x1b[") {
		t.Errorf("no colour was asked for\n%q", buf.String())
	}

	r2, buf2 := testRail("sync", false, clock)
	r2.color = true
	r2.Header()
	_ = r2.Verdict(nil, "ok")
	if !strings.Contains(buf2.String(), "\x1b[1;32mOK\x1b[0m") {
		t.Errorf("OK should be green when colour is on\n%q", buf2.String())
	}
}

func TestRail_asciiFallback(t *testing.T) {

	clock := newClock()
	r, buf := testRail("sync", false, clock)
	r.unicode = false

	r.Header()
	r.Handle(started(domain.StageSync))
	r.Handle(finished("0 mirrors"))
	_ = r.Verdict(nil, "ok")

	got := buf.String()
	for _, want := range []string{"+- Sync\n", "|    0 mirrors", "\\- OK  ok"} {
		if !strings.Contains(got, want) {
			t.Errorf("ASCII output should contain %q\n%s", want, got)
		}
	}
	for _, glyph := range []string{"│", "├", "╰"} {
		if strings.Contains(got, glyph) {
			t.Errorf("ASCII output contains %q\n%s", glyph, got)
		}
	}
}

// An error the rail showed must not be printed a second time on a terminal,
// but must still reach stderr when stdout is a pipe or file.
func TestShouldPrintError(t *testing.T) {

	defer func(f func() bool) { stdoutIsTerminal = f }(stdoutIsTerminal)

	shown := markReported(errors.New("boom"))
	plain := errors.New("boom")

	stdoutIsTerminal = func() bool { return true }
	if ShouldPrintError(shown) {
		t.Error("a reported error on a terminal should not be repeated")
	}
	if !ShouldPrintError(plain) {
		t.Error("an unreported error must always be printed")
	}

	stdoutIsTerminal = func() bool { return false }
	if !ShouldPrintError(shown) {
		t.Error("a reported error must still reach stderr when stdout is not a terminal")
	}

	if ExitCode(markReported(&domain.PartialError{Summary: "x"})) != ExitPartial {
		t.Error("marking an error as reported must not change its exit status")
	}
}

func TestFormatElapsed(t *testing.T) {
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{
		{400 * time.Millisecond, "0.4s"},
		{1800 * time.Millisecond, "1.8s"},
		{52 * time.Second, "52s"},
		{184 * time.Second, "3m 04s"},
	} {
		if got := formatElapsed(tt.d); got != tt.want {
			t.Errorf("formatElapsed(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestHealthReport_rail(t *testing.T) {

	clock := newClock()
	r, buf := testRail("health", false, clock)
	r.Header()

	report := &health.HealthReport{
		Status:       "warning",
		Repositories: health.KindHealth{Total: 75, Healthy: 75},
		Gists:        health.KindHealth{Total: 3, Healthy: 3},
		Sync: health.SyncHealth{
			CompletedAt: clock.t.Add(-134 * time.Minute).Format(time.RFC3339),
			AgeSeconds:  secs(134 * 60),
			LimitHours:  48,
		},
		Snapshots: health.SnapshotHealth{
			Count: 7, Size: 1 << 30, Latest: "2026-12-02T10-02-11Z.tar.zst",
			LatestComplete: "2026-12-02T10-02-11Z.tar.zst", LimitHours: 48, Stale: true,
			AgeSeconds: secs(3*24*3600 + 3600),
		},
		Disks:           []health.DiskHealth{{Path: "/data/mirrors", Free: 1 << 30, Total: 4 << 30, FreePercent: 25}},
		Warnings:        []string{"newest complete snapshot is 3 days old (limit 2 days)"},
		Recommendations: []string{"run `gitback snapshot`"},
	}
	report.Orphaned.Mirrors.Repositories = []string{"owner/old-experiment"}

	printHealthReport(r, report)

	got := buf.String()

	for _, want := range []string{
		"├─ Freshness",
		"stale\n",
		"Last sync        2h 14m ago",
		"limit 48h",
		"Last snapshot    3d 1h ago",
		"├─ Mirrors",
		"Repositories     75 healthy · 0 failed",
		"Not in inventory 1 (no longer updated)",
		"│      owner/old-experiment\n",
		"├─ Snapshots",
		"Kept             7 · ",
		"├─ Storage",
		"│    /data/mirrors\n",
		"├─ Attention\n",
		"│    ! newest complete snapshot is 3 days old (limit 2 days)\n",
		"│    fix  run `gitback snapshot`\n",
		"╰─ WARNING  1 issue",
		"exit 2",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("health output should contain %q\n%s", want, got)
		}
	}
}

func TestHealthReport_healthyRail(t *testing.T) {

	clock := newClock()
	r, buf := testRail("health", false, clock)
	r.Header()

	report := &health.HealthReport{
		Status:       "healthy",
		Repositories: health.KindHealth{Total: 1, Healthy: 1},
		Sync:         health.SyncHealth{CompletedAt: clock.t.Add(-time.Hour).Format(time.RFC3339), AgeSeconds: secs(3600), LimitHours: 48},
	}

	printHealthReport(r, report)

	got := buf.String()
	if !strings.Contains(got, "╰─ OK  healthy") || !strings.Contains(got, "exit 0") {
		t.Errorf("unexpected closing line\n%s", got)
	}
	if !strings.Contains(got, "Last snapshot    none yet") {
		t.Errorf("no snapshots should say so\n%s", got)
	}
	if strings.Contains(got, "Attention") {
		t.Errorf("a healthy report has nothing needing attention\n%s", got)
	}
}

func TestAgo(t *testing.T) {
	for _, tt := range []struct {
		d    time.Duration
		want string
	}{
		{20 * time.Second, "just now"},
		{12 * time.Minute, "12m ago"},
		{134 * time.Minute, "2h 14m ago"},
		{50 * time.Hour, "2d 2h ago"},
		{-time.Hour, "just now"},
	} {
		if got := ago(tt.d); got != tt.want {
			t.Errorf("ago(%v) = %q, want %q", tt.d, got, tt.want)
		}
	}
}

func TestAdvice_everyListedCauseHasBoth(t *testing.T) {
	for cause, a := range causeAdvice {
		if a.what == "" || a.fix == "" {
			t.Errorf("%s needs both a description and a fix", cause)
		}
	}
}

func secs(n int64) *int64 { return &n }
