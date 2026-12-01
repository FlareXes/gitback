package mirror

import (
	"context"
	"fmt"
	"os"
	"sync"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// syncKind mirrors every repo of one kind listed in its inventory, using
// the worker pool, and returns one Outcome per repo. Repositories and gists
// go through this same code; only the inventory file and the wording of
// messages differ, and both come from kind.
func (e *Engine) syncKind(ctx context.Context, kind domain.Kind) ([]domain.Outcome, error) {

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
		dispatchErr <- e.dispatchJobs(ctx, kind, jobs)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	var outcomes []domain.Outcome

	for result := range results {
		outcomes = append(outcomes, result)
	}

	if err := <-dispatchErr; err != nil {
		return nil, err
	}

	return outcomes, nil
}

// kindNoun is how a kind is named in messages to a person.
func kindNoun(kind domain.Kind) string {
	if kind == domain.KindGist {
		return "Gist"
	}
	return "Repository"
}

// progressLabel is the "[REPO]" / "[GIST]" tag printed before each repo.
func progressLabel(repo domain.Repo) string {
	if repo.Kind == domain.KindGist {
		// The tag already says "gist", so show the bare ID.
		return "[GIST] " + repo.Name
	}
	return "[REPO] " + repo.Key()
}

// dispatchJobs feeds the inventory of one kind to the worker pool and
// closes jobs when done.
//
// A missing inventory file means discovery hasn't run yet and is not an
// error: sync should still succeed with zero repos, so a fresh install
// doesn't fail before init/discover have been run. Any other read error
// (permissions, corruption) is real and must propagate, or sync would
// silently process zero repos and report success.
func (e *Engine) dispatchJobs(ctx context.Context, kind domain.Kind, jobs chan<- domain.Repo) error {

	defer close(jobs)

	inventoryFile := e.paths.Inventory(kind)
	noun := kindNoun(kind)

	repos, err := store.ReadInventory(inventoryFile, kind)

	if err != nil {

		// If inventory file doesn't exist, return early
		if os.IsNotExist(err) {

			e.logger.Emit(
				logging.Events.Inventory.Missing,
				logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
			)

			e.progress.Linef("[WARN] %s inventory missing. Run: gitback discover", noun)

			return nil
		}

		// If there's a different error reading the inventory, log it and return
		// Such as: permission denied, file corrupted, a line that is not a
		// valid clone URL.
		e.logger.Emit(
			logging.Events.Inventory.ReadFailed,
			logging.WithError(err),
			logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
		)

		return fmt.Errorf("read %s inventory %s: %w", kind, inventoryFile, err)
	}

	if len(repos) == 0 {

		e.logger.Emit(
			logging.Events.Inventory.Empty,
			logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
		)

		e.progress.Linef("[WARN] %s inventory empty. Run: gitback discover", noun)

		return nil
	}

	for _, repo := range repos {

		// Stop feeding new jobs once cancellation is requested (Ctrl+C or
		// a disk-full abort) — else every remaining repo gets dispatched
		// and fails near-instantly, flooding stdout and the log instead of
		// stopping promptly.
		if ctx.Err() != nil {
			break
		}

		e.progress.Line(progressLabel(repo))

		jobs <- repo
	}

	return nil
}
