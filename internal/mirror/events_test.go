package mirror

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
)

// eventLog collects the events an engine reports. Workers report from
// several goroutines, hence the lock.
type eventLog struct {
	mu     sync.Mutex
	events []domain.Event
}

func (l *eventLog) progress() domain.Progress {
	return func(e domain.Event) {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.events = append(l.events, e)
	}
}

func (l *eventLog) of(kind domain.EventKind) []domain.Event {
	l.mu.Lock()
	defer l.mu.Unlock()

	var out []domain.Event
	for _, e := range l.events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// Each mirror reports what happened to it, so the person sees "cloned" and
// "updated" as they occur, and an up-to-date mirror is reported as such (to
// be shown only when verbose).
func TestSyncMirror_reportsWhatHappened(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	var log eventLog
	e.progress = log.progress()

	ctx := context.Background()

	if err := e.syncMirror(ctx, testRepo); err != nil {
		t.Fatal(err)
	}
	changed := log.of(domain.EventMirrorChanged)
	if len(changed) != 1 || changed[0].Text != domain.ChangeCloned || changed[0].Subject != testRepo.Key() {
		t.Fatalf("after the first sync, changed events = %+v, want one %q", changed, domain.ChangeCloned)
	}

	if err := e.syncMirror(ctx, testRepo); err != nil {
		t.Fatal(err)
	}
	if n := len(log.of(domain.EventMirrorUnchanged)); n != 1 {
		t.Fatalf("a sync with nothing new reported %d unchanged events, want 1", n)
	}
	if n := len(log.of(domain.EventMirrorChanged)); n != 1 {
		t.Fatalf("a sync with nothing new reported a change (%d changed events)", n)
	}

	pushNewBranch(t, remote, "feature")

	if err := e.syncMirror(ctx, testRepo); err != nil {
		t.Fatal(err)
	}
	changed = log.of(domain.EventMirrorChanged)
	if len(changed) != 2 || changed[1].Text != domain.ChangeUpdated {
		t.Fatalf("after a push, changed events = %+v, want a second one %q", changed, domain.ChangeUpdated)
	}
}

// A failed mirror is reported once, with its cause. A mirror that was only
// interrupted is not: after Ctrl+C there can be dozens.
func TestSync_reportsFailuresButNotInterruptions(t *testing.T) {

	fn := func(_ context.Context, repo domain.Repo) error {
		switch repo.Name {
		case "slow":
			return errors.New("fatal: could not read from remote repository: Permission denied")
		case "fast":
			return context.Canceled
		}
		return nil
	}

	e := poolEngine(t, 2, []string{slowRepo, fastRepo}, []string{gistOne}, fn)

	var log eventLog
	e.progress = log.progress()

	_ = e.Sync(context.Background())

	failed := log.of(domain.EventMirrorFailed)
	if len(failed) != 1 || failed[0].Subject != "owner/slow" || !strings.Contains(failed[0].Text, "Permission denied") {
		t.Fatalf("failed events = %+v, want exactly owner/slow", failed)
	}

	// Every mirror, however it ended, advances the running count.
	working := log.of(domain.EventWorking)
	if len(working) != 3 {
		t.Fatalf("got %d working events, want one per mirror (3)", len(working))
	}
	last := 0
	for _, w := range working {
		if w.Total != 3 {
			t.Errorf("working event total = %d, want 3", w.Total)
		}
		if w.Done > last {
			last = w.Done
		}
	}
	if last != 3 {
		t.Errorf("the count reached %d, want 3", last)
	}
}

// The stage is opened and closed around the sync, and its one-line result
// counts every mirror.
func TestSync_reportsItsStage(t *testing.T) {

	e := poolEngine(t, 2, []string{slowRepo, fastRepo}, nil, func(context.Context, domain.Repo) error { return nil })
	e.cfg.GitHub.BackupGists = false

	var log eventLog
	e.progress = log.progress()

	if err := e.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	started := log.of(domain.EventStageStarted)
	finished := log.of(domain.EventStageFinished)

	if len(started) != 1 || started[0].Stage != domain.StageSync {
		t.Fatalf("started events = %+v", started)
	}
	if len(finished) != 1 || !strings.HasPrefix(finished[0].Text, "2 mirrors · ") || !strings.HasSuffix(finished[0].Text, "· 0 failed") {
		t.Fatalf("finished events = %+v", finished)
	}
}
