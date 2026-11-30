// internal/mirror/worker_test.go

package mirror

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/state"
)

// TestWorker_cancelledError_setsCancelledCause: a syncFn returning
// a context-cancellation error must produce an Asset with
// Cause == CauseCancelled, not just LastSuccess=false indistinguishable
// from a real failure.
func TestBuildAsset_cancelledError_setsCancelledCause(t *testing.T) {

	got := buildAsset("owner/repo", context.Canceled)

	if got.LastSuccess {
		t.Error("LastSuccess = true, want false for a cancelled sync")
	}
	if got.Cause != logging.CauseCancelled {
		t.Errorf("Cause = %q, want %q", got.Cause, logging.CauseCancelled)
	}
}

// TestBuildAsset_genuineError_leavesCauseEmpty confirms an ordinary,
// unclassified failure is never mislabeled as cancelled.
func TestBuildAsset_genuineError_leavesCauseEmpty(t *testing.T) {

	got := buildAsset("owner/repo", errors.New("authentication failed"))

	if got.LastSuccess {
		t.Error("LastSuccess = true, want false for a genuine failure")
	}
	if got.Cause != "" {
		t.Errorf("Cause = %q, want empty for an unclassified failure", got.Cause)
	}
}

// TestBuildAsset_success_marksHealthyWithNoCause confirms a
// successful sync carries no Cause or Error at all.
func TestBuildAsset_success_marksHealthyWithNoCause(t *testing.T) {

	got := buildAsset("owner/repo", nil)

	if !got.LastSuccess {
		t.Error("LastSuccess = false, want true for a successful sync")
	}
	if got.Cause != "" {
		t.Errorf("Cause = %q, want empty on success", got.Cause)
	}
	if got.Error != "" {
		t.Errorf("Error = %q, want empty on success", got.Error)
	}
}

func TestBuildAsset_diskFullIsFailureNotInterruption(t *testing.T) {
	a := buildAsset("org/repo", fmt.Errorf("clone: %w", syscall.ENOSPC))

	if a.LastSuccess || a.Cause != logging.CauseDiskFull {
		t.Errorf("got %+v, want failed asset with cause disk_full", a)
	}
}

// Each inventory entry must be synced exactly once. A worker that ran
// syncFn a second time while building the result would double every
// clone/fetch and record the outcome of the second attempt only.
func TestWorker_syncsEachJobExactlyOnce(t *testing.T) {

	e := &Engine{}

	var calls int
	syncFn := func(context.Context, domain.Repo) error { calls++; return nil }

	jobs := make(chan domain.Repo, 1)
	results := make(chan state.Asset, 1)
	jobs <- domain.Repo{Kind: domain.KindRepository, Owner: "owner", Name: "repo"}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(1)
	e.worker(context.Background(), syncFn, jobs, results, &wg)

	if calls != 1 {
		t.Errorf("syncFn ran %d times, want 1", calls)
	}
}

// The first disk-full result must stop the whole run, because every
// other worker is about to hit the same wall.
func TestWorker_diskFullAbortsRun(t *testing.T) {

	var cause error
	e := &Engine{abort: func(err error) { cause = err }}

	full := fmt.Errorf("clone: %w", syscall.ENOSPC)
	syncFn := func(context.Context, domain.Repo) error { return full }

	jobs := make(chan domain.Repo, 1)
	results := make(chan state.Asset, 1)
	jobs <- domain.Repo{Kind: domain.KindRepository, Owner: "owner", Name: "repo"}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(1)
	e.worker(context.Background(), syncFn, jobs, results, &wg)

	if !errors.Is(cause, syscall.ENOSPC) {
		t.Errorf("abort cause = %v, want the disk-full error", cause)
	}
}
