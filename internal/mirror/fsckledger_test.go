package mirror

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

func TestFsckLedger_due(t *testing.T) {

	day := 24 * time.Hour
	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	l := newFsckLedger()
	l.passed("owner/a", t0)

	tests := []struct {
		name     string
		key      string
		now      time.Time
		interval time.Duration
		want     bool
	}{
		{"interval 0 checks every time", "owner/a", t0, 0, true},
		{"never checked is due", "owner/b", t0, 7 * day, true},
		{"recent pass is not due", "owner/a", t0.Add(6 * day), 7 * day, false},
		{"exactly at the interval is due", "owner/a", t0.Add(7 * day), 7 * day, true},
		{"old pass is due", "owner/a", t0.Add(30 * day), 7 * day, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := l.due(tt.key, tt.now, tt.interval); got != tt.want {
				t.Errorf("due = %v, want %v", got, tt.want)
			}
		})
	}

	l.forget("owner/a")
	if !l.due("owner/a", t0, 7*day) {
		t.Error("a forgotten mirror must be due again")
	}
}

// clock is a settable time source for the engine.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

// With an interval set, a mirror that passed a check recently is not
// checked again, and is checked once the interval has gone by.
func TestSync_fsckIntervalSkipsRecentlyVerifiedMirrors(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)
	e.cfg.Sync.FsckIntervalDays = 7

	c := &clock{t: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	e.now = c.now

	key := testRepo.Key()
	run := func(at time.Time) {
		t.Helper()
		c.t = at
		if err := e.syncMirror(context.Background(), testRepo); err != nil {
			t.Fatalf("syncMirror: %v", err)
		}
	}
	passedAt := func() time.Time {
		at, ok := e.fsck.lastPassed(key)
		if !ok {
			t.Fatal("no passed check recorded")
		}
		return at
	}

	t0 := c.t

	// First sync clones. A fresh clone has not been checked.
	run(t0)
	if _, ok := e.fsck.lastPassed(key); ok {
		t.Error("a fresh clone was recorded as checked")
	}

	// Second sync: an existing mirror with no record is checked.
	run(t0.Add(time.Hour))
	if got := passedAt(); !got.Equal(t0.Add(time.Hour)) {
		t.Errorf("passed at %v, want the second sync's time", got)
	}

	// Third sync, a day later: inside the interval, so skipped, so the
	// recorded time does not move.
	run(t0.Add(25 * time.Hour))
	if got := passedAt(); !got.Equal(t0.Add(time.Hour)) {
		t.Errorf("passed at %v: the check ran although it was not due", got)
	}

	// Ten days later: due again.
	run(t0.Add(240 * time.Hour))
	if got := passedAt(); !got.Equal(t0.Add(240 * time.Hour)) {
		t.Errorf("passed at %v: the check did not run although it was due", got)
	}
}

// Interval 0 is the old behaviour: check every time, and keep no record.
func TestSync_fsckIntervalZeroChecksEveryTime(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	c := &clock{t: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	e.now = c.now

	for i := 0; i < 3; i++ {
		c.t = c.t.Add(time.Hour)
		if err := e.syncMirror(context.Background(), testRepo); err != nil {
			t.Fatal(err)
		}
	}

	// The third sync was an update that ran fsck, at the third sync's time.
	at, ok := e.fsck.lastPassed(testRepo.Key())
	if !ok || !at.Equal(c.t) {
		t.Errorf("last passed = %v (recorded %v), want %v", at, ok, c.t)
	}
}

// A mirror whose update fails is the one worth checking next time, even
// though it passed a check a moment ago.
func TestRefreshMirror_failedUpdateMakesTheMirrorDue(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)
	e.cfg.Sync.FsckIntervalDays = 7
	e.cfg.Sync.RetryAttempts = 1

	ctx := context.Background()

	for i := 0; i < 2; i++ { // clone, then a checked update
		if err := e.syncMirror(ctx, testRepo); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := e.fsck.lastPassed(testRepo.Key()); !ok {
		t.Fatal("setup: expected a recorded check")
	}

	// Point the mirror at a remote that is gone, so the next update fails.
	gone := filepath.Join(t.TempDir(), "gone.git")
	if out, err := exec.Command("git", "-C", e.mirrorPath(testRepo), "remote", "set-url", "origin", gone).CombinedOutput(); err != nil {
		t.Fatalf("setup: %v: %s", err, out)
	}

	// Inside the interval the check is skipped, the update runs and fails.
	if err := e.refreshMirror(ctx, testRepo); err == nil {
		t.Fatal("expected the update to fail")
	}

	if _, ok := e.fsck.lastPassed(testRepo.Key()); ok {
		t.Error("the record survived a failed update; the mirror should be due again")
	}
}

// The record has to outlive the process, or the interval would mean
// nothing to a tool that runs once a day.
func TestSync_fsckRecordIsSavedAndReloaded(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)
	e.cfg.Sync.FsckIntervalDays = 7
	e.cfg.GitHub.BackupGists = false

	if err := store.WriteInventory(e.paths.Inventory(domain.KindRepository),
		inventoryOf(t, domain.KindRepository, "https://github.com/owner/repo.git")); err != nil {
		t.Fatal(err)
	}

	c := &clock{t: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	e.now = c.now

	for i := 0; i < 2; i++ { // clone, then a checked update
		c.t = c.t.Add(time.Hour)
		if err := e.Sync(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	saved, err := store.LoadFsckState(e.paths.FsckStateFile)
	if err != nil {
		t.Fatalf("fsck.json not written: %v", err)
	}
	if at, ok := saved["owner/repo"]; !ok || !at.Equal(c.t) {
		t.Errorf("saved record = %v, want owner/repo at %v", saved, c.t)
	}

	// A new engine, as in the next day's process, starts from the file.
	next := newEngine(t, e.cfg, e.paths)
	next.loadFsckLedger()

	if _, ok := next.fsck.lastPassed("owner/repo"); !ok {
		t.Error("a new engine did not read the saved record")
	}
}

func TestFsckLedger_keepOnly(t *testing.T) {

	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	l := newFsckLedger()
	l.passed("owner/kept", t0)
	l.passed("owner/gone", t0)
	l.passed("gist/abc111", t0)

	repos := inventoryOf(t, domain.KindRepository, "https://github.com/owner/kept.git")
	l.keepOnly(repos)

	got := l.snapshot()
	if len(got) != 1 || !got["owner/kept"].Equal(t0) {
		t.Errorf("ledger = %v, want only owner/kept at %v", got, t0)
	}
}

// fsck.json follows the inventory: after a sync, it holds no mirror the
// inventory does not list, whether that is a repository gone from GitHub or a
// gist whose backup was switched off.
func TestSync_fsckStateDropsMirrorsNotInTheInventory(t *testing.T) {

	fn := func(context.Context, domain.Repo) error { return nil }
	e := poolEngine(t, 1, []string{fastRepo}, []string{gistOne}, fn)
	e.cfg.Sync.FsckIntervalDays = 30
	e.cfg.GitHub.BackupGists = false

	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if err := store.SaveFsckState(e.paths.FsckStateFile, t0, map[string]time.Time{
		"owner/fast":  t0, // listed
		"owner/gone":  t0, // deleted upstream
		"gist/abc111": t0, // listed, but gists are switched off
	}); err != nil {
		t.Fatal(err)
	}

	if err := e.Sync(t.Context()); err != nil {
		t.Fatalf("Sync() = %v", err)
	}

	got, err := store.LoadFsckState(e.paths.FsckStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got["owner/fast"].Equal(t0) {
		t.Errorf("fsck.json = %v, want only owner/fast at %v", got, t0)
	}
}

// A failure to read the inventory must not empty the ledger: nothing is known
// about what the inventory lists, so nothing is dropped.
func TestSync_fsckStateIsKeptWhenTheInventoryCannotBeRead(t *testing.T) {

	fn := func(context.Context, domain.Repo) error { return nil }
	e := poolEngine(t, 1, []string{fastRepo}, nil, fn)
	e.cfg.Sync.FsckIntervalDays = 30

	if err := os.Remove(e.paths.Inventory(domain.KindRepository)); err != nil {
		t.Fatal(err)
	}

	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	if err := store.SaveFsckState(e.paths.FsckStateFile, t0, map[string]time.Time{"owner/fast": t0}); err != nil {
		t.Fatal(err)
	}

	if err := e.Sync(t.Context()); err == nil {
		t.Fatal("Sync() succeeded without an inventory")
	}

	got, err := store.LoadFsckState(e.paths.FsckStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Errorf("fsck.json = %v, want owner/fast kept", got)
	}
}
