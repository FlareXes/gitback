package mirror

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

var sixRepos = []string{
	"https://github.com/o/a.git", "https://github.com/o/b.git",
	"https://github.com/o/c.git", "https://github.com/o/d.git",
	"https://github.com/o/e.git", "https://github.com/o/f.git",
}

// interruptedSync runs a one-worker sync over sixRepos that is cancelled
// right after the first repository succeeds, and returns the engine and the
// state it saved. withMirrors says whether every repo already has a mirror
// on disk (an earlier sync made them) or none does (a first run).
func interruptedSync(t *testing.T, withMirrors bool) (*Engine, *store.MirrorState) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	first := true
	fn := func(c context.Context, repo domain.Repo) error {
		if first {
			first = false
			cancel()
			return nil
		}
		return c.Err()
	}

	e := poolEngine(t, 1, sixRepos, nil, fn)
	e.cfg.GitHub.BackupGists = false

	if withMirrors {
		repos, err := store.ReadInventory(e.paths.Inventory(domain.KindRepository), domain.KindRepository)
		if err != nil {
			t.Fatal(err)
		}
		for _, repo := range repos {
			if err := os.MkdirAll(e.mirrorPath(repo), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}

	if err := e.Sync(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Sync() = %v, want context.Canceled", err)
	}

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}

	return e, state
}

// The record must list every repo of the inventory, including the ones the
// pool never reached. Before, they simply were not in mirrors.json, so
// nothing said they were not backed up.
func TestSync_interruptedRunRecordsTheWholeInventory(t *testing.T) {

	_, state := interruptedSync(t, true)

	if len(state.Repositories) != len(sixRepos) {
		t.Fatalf("recorded %d of %d repositories", len(state.Repositories), len(sixRepos))
	}

	// With a mirror on disk, an interrupted repo is only unfinished.
	for _, o := range state.Repositories {
		if o.LastSuccess {
			continue
		}
		if o.Cause != domain.CauseCancelled {
			t.Errorf("%s: Cause = %q, want cancelled (its mirror exists)", o.Key, o.Cause)
		}
	}
}

// Interrupted means "the mirror is fine, the sync did not finish", which is
// only true when there is a mirror. One that was never cloned is not backed
// up, so it is recorded as a failure.
func TestSync_interruptedBeforeFirstCloneIsRecordedAsFailed(t *testing.T) {

	_, state := interruptedSync(t, false)

	if len(state.Repositories) != len(sixRepos) {
		t.Fatalf("recorded %d of %d repositories", len(state.Repositories), len(sixRepos))
	}

	succeeded, failed := 0, 0
	for _, o := range state.Repositories {
		switch {
		case o.LastSuccess:
			succeeded++
		case o.Cause == domain.CauseCancelled:
			t.Errorf("%s has no mirror but is recorded as merely interrupted", o.Key)
		default:
			failed++
			if !strings.Contains(o.Error, "no mirror yet") || !strings.Contains(o.Error, "gitback sync") {
				t.Errorf("%s: error %q does not say what happened and what to do", o.Key, o.Error)
			}
		}
	}

	if succeeded != 1 || failed != len(sixRepos)-1 {
		t.Errorf("succeeded = %d, failed = %d, want 1 and %d", succeeded, failed, len(sixRepos)-1)
	}
}

// A run that was cut short did not complete a sync. It keeps the finish time
// of the last one that did, so the freshness check in `health` still sees how
// long ago a whole sync last ran.
func TestSync_interruptedRunKeepsTheLastCompletedTime(t *testing.T) {

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	e := poolEngine(t, 1, sixRepos, nil, func(c context.Context, _ domain.Repo) error {
		cancel()
		return c.Err()
	})
	e.cfg.GitHub.BackupGists = false

	earlier := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := store.SaveMirrors(e.paths.MirrorsStateFile, earlier, earlier, nil, nil); err != nil {
		t.Fatal(err)
	}

	_ = e.Sync(ctx)

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}

	got, err := time.Parse(time.RFC3339, state.SyncCompletedAt)
	if err != nil {
		t.Fatalf("sync_completed_at = %q: %v", state.SyncCompletedAt, err)
	}
	if !got.Equal(earlier) {
		t.Errorf("sync_completed_at = %v, want the earlier %v", got, earlier)
	}
}

// With no earlier sync there is no finish time to keep, and an interrupted
// run must not invent one.
func TestSync_interruptedFirstRunHasNoCompletedTime(t *testing.T) {

	_, state := interruptedSync(t, false)

	if state.SyncCompletedAt != "" {
		t.Errorf("sync_completed_at = %q, want none: no sync has completed", state.SyncCompletedAt)
	}
}

// A run that went to the end still stamps its own finish time.
func TestSync_completedRunStampsItsFinishTime(t *testing.T) {

	e := poolEngine(t, 2, sixRepos, nil, func(context.Context, domain.Repo) error { return nil })
	e.cfg.GitHub.BackupGists = false

	before := time.Now().Add(-time.Second)

	if err := e.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}

	got, err := time.Parse(time.RFC3339, state.SyncCompletedAt)
	if err != nil {
		t.Fatalf("sync_completed_at = %q: %v", state.SyncCompletedAt, err)
	}
	if got.Before(before.Truncate(time.Second)) {
		t.Errorf("sync_completed_at = %v, want about now", got)
	}
}
