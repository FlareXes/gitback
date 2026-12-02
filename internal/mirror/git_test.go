package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
)

// putFakeGit puts a `git` that runs script first on PATH for this test.
func putFakeGit(t *testing.T, script string) {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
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
