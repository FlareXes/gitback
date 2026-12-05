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

// buildOutcome builds the domain.Outcome outcome for one sync attempt,
// given its name and whatever error (if any) syncFn returned.
//
// Extracted as its own pure function specifically so this
// classification logic — success vs. genuine failure vs. cancelled —
// can be tested directly, with no channels, no WaitGroup, no
// goroutines at all.
func buildOutcome(key string, err error) domain.Outcome {

	if err == nil {
		return domain.Outcome{
			Key:         key,
			LastSuccess: true,
		}
	}

	// Classified from the specific error returned, not ctx.Err() at some
	// later point — see mirror.go's isCancelled doc comment. A genuine
	// failure on one repo must never be misclassified just because
	// another repo's cancellation flipped the shared context at the same
	// moment. Disk-full is checked first: it is a real failure.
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

		// First disk-full wins; later calls are no-ops.
		if store.IsDiskFull(err) && e.abort != nil {
			e.abort(err)
		}

		outcome := buildOutcome(repo.Key(), err)
		outcome.Kind = repo.Kind

		results <- outcome
	}
}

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
