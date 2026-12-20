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

// buildOutcome turns the result of one sync attempt into a domain.Outcome,
// classifying a failure as disk-full, cancelled or another cause. It is a
// pure function so the classification can be tested without goroutines.
func buildOutcome(key string, err error) domain.Outcome {

	if err == nil {
		return domain.Outcome{
			Key:         key,
			LastSuccess: true,
		}
	}

	// The class comes from this attempt's own error, not from ctx.Err().
	// The shared context may be cancelled by another worker at any moment,
	// and a repo that failed for its own reasons must not be relabelled as
	// interrupted because of it. Disk-full is tested first because it also
	// cancels the context, yet is a real failure.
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

// worker syncs repositories from jobs until the channel is closed, sending one
// outcome per repository on results.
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

// startWorkers starts the configured number of workers on the same job and
// result channels. The caller waits on wg and closes results afterwards.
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
