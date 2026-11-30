// internal/mirror/repository.go

package mirror

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/state"
)

func (e *Engine) syncRepositories(ctx context.Context) ([]domain.Outcome, error) {

	jobs := make(chan domain.Repo)
	results := make(chan domain.Outcome)

	var wg sync.WaitGroup

	e.startWorkers(
		ctx,
		e.syncMirror,
		jobs,
		results,
		&wg,
	)

	dispatchErr := make(chan error, 1)

	go func() {
		dispatchErr <- e.dispatchRepositoryJobs(ctx, jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	var repositories []domain.Outcome

	for result := range results {

		repositories = append(
			repositories,
			result,
		)
	}

	if err := <-dispatchErr; err != nil {
		return nil, err
	}

	return repositories, nil
}

// dispatchRepositoryJobs feeds the repository inventory to the worker
// pool. A missing inventory file means discovery hasn't run yet and is
// not an error — sync should still succeed with zero repositories so a
// fresh install doesn't fail before init/discover have been run. Any
// other read error (permissions, corruption) is real and must
// propagate, or sync would silently process zero repositories and
// report success.
func (e *Engine) dispatchRepositoryJobs(ctx context.Context, jobs chan<- domain.Repo) error {

	defer close(jobs)

	repositories, err := state.ReadInventory(e.layout.RepositoryInventoryFile, domain.KindRepository)

	if err != nil {

		// If inventory file doesn't exist, return early
		if os.IsNotExist(err) {

			e.logger.Emit(
				logging.Events.Inventory.Missing,
				logging.WithDetails(map[string]any{"inventory_file": e.layout.RepositoryInventoryFile}),
			)

			fmt.Println(
				"[WARN] Repository inventory missing. Run: gitback discover",
			)

			return nil
		}

		// If there's a different error reading the inventory, log it and return
		// Such as: permission denied, file corrupted, etc.
		e.logger.Emit(
			logging.Events.Inventory.ReadFailed,
			logging.WithError(err),
			logging.WithDetails(map[string]any{"inventory_file": e.layout.RepositoryInventoryFile}),
		)

		return fmt.Errorf(
			"read repository inventory %s: %w",
			e.layout.RepositoryInventoryFile,
			err,
		)
	}

	if len(repositories) == 0 {

		e.logger.Emit(
			logging.Events.Inventory.Empty,
			logging.WithDetails(map[string]any{"inventory_file": e.layout.RepositoryInventoryFile}),
		)

		fmt.Println(
			"[WARN] Repository inventory empty. Run: gitback discover",
		)

		return nil
	}

	for _, repo := range repositories {

		// Stop feeding new jobs once cancellation is requested — else
		// every remaining repo gets dispatched and fails near-instantly,
		// flooding stdout and the log instead of stopping promptly.
		if ctx.Err() != nil {
			break
		}

		jobs <- repo
		fmt.Printf("[REPO] %s\n", repo.Key())
	}

	return nil
}
