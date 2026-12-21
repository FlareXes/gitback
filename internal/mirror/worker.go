package mirror

import (
	"context"
	"sync"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// SyncFunc brings one repo's mirror up to date.
type SyncFunc func(
	context.Context,
	domain.Repo,
) error

// buildOutcome turns the result of syncing one repository into the
// domain.Outcome that goes into mirrors.json. A nil error is a success. A
// failure gets a cause: disk-full, cancelled, or whatever the git error
// message established (authentication, not found, network and so on), or no
// cause when it could not be established.
//
// The cause is read from the attempt's own error, never from the shared
// context's state. Another worker may cancel that context at any moment, and
// a repository that failed for its own reasons must not be relabelled as
// interrupted. It is a pure function so each case can be tested without
// goroutines.
func buildOutcome(key string, err error) domain.Outcome {

	if err == nil {
		return domain.Outcome{
			Key:         key,
			LastSuccess: true,
		}
	}

	// Disk-full is tested first: it also cancels the shared context, so
	// without the order a full disk would look like an interruption, yet it
	// is a real failure.
	cause := domain.Cause("")
	switch {
	case store.IsDiskFull(err):
		cause = domain.CauseDiskFull
	case domain.IsCancelled(err):
		cause = domain.CauseCancelled
	default:
		// Set only when git's own message made the category certain.
		cause = causeOf(err)
	}

	return domain.Outcome{
		Key:         key,
		LastSuccess: false,
		Cause:       cause,
		Error:       err.Error(),
	}
}

// worker is one member of the pool. It takes repositories from jobs one at a
// time, syncs each with syncFn, and sends one Outcome per repository on
// results, until jobs is closed. It calls wg.Done when it returns.
//
// If a sync fails because the disk is full, the worker stops the whole run
// through e.abort. The remaining workers then see a cancelled context and
// report their repositories as interrupted.
func (e *Engine) worker(
	ctx context.Context,
	syncFn SyncFunc,
	jobs <-chan domain.Repo,
	results chan<- domain.Outcome,
	wg *sync.WaitGroup,
) {

	defer wg.Done()

	for repo := range jobs {

		err := syncFn(ctx, repo)

		// Stops the whole run. Every worker may reach this, but only the
		// first abort sets the cause; the rest are no-ops.
		if store.IsDiskFull(err) && e.abort != nil {
			e.abort(err)
		}

		outcome := buildOutcome(repo.Key(), err)
		outcome.Kind = repo.Kind

		results <- outcome
	}
}

// startWorkers starts sync.workers goroutines running worker, all reading the
// same jobs channel and writing the same results channel, so the work is
// shared out as each one becomes free. The caller waits on wg and closes
// results afterwards.
func (e *Engine) startWorkers(
	ctx context.Context,
	syncFn SyncFunc,
	jobs <-chan domain.Repo,
	results chan<- domain.Outcome,
	wg *sync.WaitGroup,
) {

	for i := 0; i < e.cfg.Sync.Workers; i++ {

		wg.Add(1)

		go e.worker(
			ctx,
			syncFn,
			jobs,
			results,
			wg,
		)
	}
}
