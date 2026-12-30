package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/tools"
)

// putFakeGit puts a `git` that runs script first among the tool directories for
// this test.
func putFakeGit(t *testing.T, script string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(tools.SetDirs(append([]string{dir}, tools.Dirs()...)...))
}

func TestRunGit_hungCommandTimesOutOnceAndIsNotACancellation(t *testing.T) {

	putFakeGit(t, "exec sleep 30")

	e := newSyncEngine(t, "")
	e.timeout = 100 * time.Millisecond
	e.cfg.Sync.RetryAttempts = 3

	repo := domain.Repo{Kind: domain.KindRepository, Owner: "alice", Name: "one"}

	start := time.Now()
	_, err := e.runGit(context.Background(), repo, nil, "version")
	elapsed := time.Since(start)

	if !errors.Is(err, ErrGitTimeout) {
		t.Fatalf("want ErrGitTimeout, got %v", err)
	}
	if domain.IsCancelled(err) {
		t.Fatalf("a hung git must not look like the user cancelling: %v", err)
	}

	// One attempt only: three attempts plus backoff would take over 15s.
	if elapsed > 5*time.Second {
		t.Fatalf("a timeout should not be retried; took %s", elapsed)
	}
}

func TestRunGit_cancellationIsNotATimeout(t *testing.T) {

	putFakeGit(t, "exec sleep 30")

	e := newSyncEngine(t, "")
	e.timeout = time.Minute

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()

	repo := domain.Repo{Kind: domain.KindRepository, Owner: "alice", Name: "one"}

	_, err := e.runGit(ctx, repo, nil, "version")

	if errors.Is(err, ErrGitTimeout) {
		t.Fatalf("Ctrl-C reported as a timeout: %v", err)
	}
	if !domain.IsCancelled(err) {
		t.Fatalf("want a cancellation, got %v", err)
	}
}

func TestIsolatedGitEnv_stopsStalledConnections(t *testing.T) {

	env := newSyncEngine(t, "").isolatedGitEnv()

	if v, n := envValue(env, "GIT_HTTP_LOW_SPEED_LIMIT"); n != 1 || v != "1000" {
		t.Errorf("GIT_HTTP_LOW_SPEED_LIMIT = %q (x%d)", v, n)
	}
	if v, n := envValue(env, "GIT_HTTP_LOW_SPEED_TIME"); n != 1 || v != "120" {
		t.Errorf("GIT_HTTP_LOW_SPEED_TIME = %q (x%d)", v, n)
	}
}

// With no limit (the default) a slow command is left alone: nothing in the
// context carries a deadline, and the command runs to the end.
func TestRunGit_noLimitByDefault(t *testing.T) {

	putFakeGit(t, "sleep 0.3\necho done")

	e := newSyncEngine(t, "")
	e.cfg.Sync.GitTimeoutMinutes = 0

	if e.gitTimeout() != 0 {
		t.Fatalf("gitTimeout = %s, want 0 (no limit)", e.gitTimeout())
	}

	ctx, cancel := e.withGitTimeout(context.Background())
	defer cancel()

	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		t.Fatal("with no limit the context must have no deadline")
	}

	out, err := e.runGit(context.Background(), testRepo, nil, "version")
	if err != nil {
		t.Fatalf("a slow but healthy command must succeed: %v", err)
	}
	if string(out) != "done\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestWithGitTimeout_limitSetGivesADeadline(t *testing.T) {
	e := newSyncEngine(t, "")
	e.cfg.Sync.GitTimeoutMinutes = 5

	ctx, cancel := e.withGitTimeout(context.Background())
	defer cancel()

	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		t.Fatal("a configured limit must set a deadline")
	}
}
