// internal/mirror/worker.go

package mirror

import (
	"context"
	"sync"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/filesystem"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/state"
)

// SyncFunc brings one repo's mirror up to date.
type SyncFunc func(
	context.Context,
	domain.Repo,
) error

// buildAsset builds the state.Asset outcome for one sync attempt,
// given its name and whatever error (if any) syncFn returned.
//
// Extracted as its own pure function specifically so this
// classification logic — success vs. genuine failure vs. cancelled —
// can be tested directly, with no channels, no WaitGroup, no
// goroutines at all.
func buildAsset(name string, err error) state.Asset {

	if err == nil {
		return state.Asset{
			Name:        name,
			LastSuccess: true,
		}
	}

	// Classified from the specific error returned, not ctx.Err() at some
	// later point — see mirror.go's isCancelled doc comment. A genuine
	// failure on one repo must never be misclassified just because
	// another repo's cancellation flipped the shared context at the same
	// moment. Disk-full is checked first: it is a real failure.
	cause := logging.Cause("")
	switch {
	case filesystem.IsDiskFull(err):
		cause = logging.CauseDiskFull
	case isCancelled(err):
		cause = logging.CauseCancelled
	}

	return state.Asset{
		Name:        name,
		LastSuccess: false,
		Cause:       cause,
		Error:       err.Error(),
	}
}

func (e *Engine) worker(
	ctx context.Context,
	syncFn SyncFunc,
	jobs <-chan domain.Repo,
	results chan<- state.Asset,
	wg *sync.WaitGroup,
) {

	defer wg.Done()

	for repo := range jobs {

		err := syncFn(ctx, repo)

		// First disk-full wins; later calls are no-ops.
		if filesystem.IsDiskFull(err) && e.abort != nil {
			e.abort(err)
		}

		results <- buildAsset(repo.Key(), err)
	}
}

func (e *Engine) startWorkers(
	ctx context.Context,
	syncFn SyncFunc,
	jobs <-chan domain.Repo,
	results chan<- state.Asset,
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
