package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
)

func TestClassifyGit(t *testing.T) {

	tests := []struct {
		name      string
		output    string
		wantCause domain.Cause
		wantRetry bool
	}{
		{"bad token", "remote: Invalid username or password.\nfatal: Authentication failed for 'https://github.com/a/b.git/'", domain.CauseAuthFailure, false},
		{"no username", "fatal: could not read Username for 'https://github.com': terminal prompts disabled", domain.CauseAuthFailure, false},
		{"401", "fatal: unable to access 'https://github.com/a/b.git/': The requested URL returned error: 401", domain.CauseAuthFailure, false},
		{"gone repo", "remote: Repository not found.\nfatal: repository 'https://github.com/a/b.git/' not found", domain.CauseNotFound, false},
		{"404", "The requested URL returned error: 404", domain.CauseNotFound, false},
		{"blocked repo", "The requested URL returned error: 403", domain.CausePermissionDenied, false},
		{"certificate", "fatal: unable to access: SSL certificate problem: unable to get local issuer certificate", domain.CauseNetworkError, false},
		{"dns", "fatal: unable to access 'https://github.com/a/b.git/': Could not resolve host: github.com", domain.CauseNetworkError, true},
		{"reset", "error: RPC failed; curl 56 OpenSSL SSL_read: Connection reset by peer", domain.CauseNetworkError, true},
		{"hung up", "fatal: the remote end hung up unexpectedly", domain.CauseNetworkError, true},
		{"bad gateway", "The requested URL returned error: 502", domain.CauseNetworkError, true},
		{"unknown", "fatal: something git has never said before", "", true},
		{"empty", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cause, retry := classifyGit(tt.output)
			if cause != tt.wantCause || retry != tt.wantRetry {
				t.Fatalf("classifyGit = (%q, retry=%t), want (%q, retry=%t)", cause, retry, tt.wantCause, tt.wantRetry)
			}
		})
	}
}

// fakeGitCounting installs a git that prints message to stderr, exits 128 and
// appends a line to a counter file each time it runs.
func fakeGitCounting(t *testing.T, message string) (count func() int) {
	t.Helper()

	counter := filepath.Join(t.TempDir(), "runs")
	putFakeGit(t, "echo run >> '"+counter+"'\necho '"+message+"' >&2\nexit 128")

	return func() int {
		b, _ := os.ReadFile(counter)
		return strings.Count(string(b), "run")
	}
}

func TestRunGit_authFailureIsNotRetriedAndKeepsGitsMessage(t *testing.T) {

	runs := fakeGitCounting(t, "fatal: Authentication failed for the repo")

	e := newSyncEngine(t, "")
	e.cfg.Sync.RetryAttempts = 3
	e.retryWait = time.Millisecond

	_, err := e.runGit(context.Background(), testRepo, nil, "fetch")

	if runs() != 1 {
		t.Fatalf("git ran %d times, want 1: bad credentials do not heal", runs())
	}
	if causeOf(err) != domain.CauseAuthFailure {
		t.Fatalf("cause = %q, want auth_failure", causeOf(err))
	}
	if !strings.Contains(err.Error(), "Authentication failed") {
		t.Fatalf("the error should carry git's message, got %q", err)
	}
}

func TestRunGit_networkFailureIsRetriedUpToTheLimit(t *testing.T) {

	runs := fakeGitCounting(t, "fatal: Could not resolve host: github.com")

	e := newSyncEngine(t, "")
	e.cfg.Sync.RetryAttempts = 3
	e.retryWait = time.Millisecond

	_, err := e.runGit(context.Background(), testRepo, nil, "fetch")

	if runs() != 3 {
		t.Fatalf("git ran %d times, want 3", runs())
	}
	if causeOf(err) != domain.CauseNetworkError {
		t.Fatalf("cause = %q, want network_error", causeOf(err))
	}
}

func TestRunGit_unknownFailureIsRetriedAndLeftUnclassified(t *testing.T) {

	runs := fakeGitCounting(t, "fatal: a message nobody has seen")

	e := newSyncEngine(t, "")
	e.cfg.Sync.RetryAttempts = 2
	e.retryWait = time.Millisecond

	_, err := e.runGit(context.Background(), testRepo, nil, "fetch")

	if runs() != 2 {
		t.Fatalf("git ran %d times, want 2", runs())
	}
	if causeOf(err) != "" {
		t.Fatalf("an unrecognised failure must not be given a cause, got %q", causeOf(err))
	}
}

func TestBuildOutcome_carriesTheGitCause(t *testing.T) {

	timeout := &gitError{cause: domain.CauseTimeout, msg: "git timed out after 1m0s", err: ErrGitTimeout}

	got := buildOutcome("alice/one", timeout)
	if got.Cause != domain.CauseTimeout || got.Error != "git timed out after 1m0s" {
		t.Fatalf("outcome = %+v", got)
	}

	if o := buildOutcome("alice/one", errors.New("plain")); o.Cause != "" {
		t.Fatalf("plain errors stay unclassified, got %q", o.Cause)
	}
}

func TestTruncateMessage(t *testing.T) {
	long := strings.Repeat("x", maxGitMessage+500)

	got := truncateMessage(long)
	if len(got) > maxGitMessage+40 || !strings.HasSuffix(got, "(truncated)") {
		t.Fatalf("not truncated: %d bytes", len(got))
	}
	if truncateMessage("short") != "short" {
		t.Fatal("short messages must pass through")
	}
}
