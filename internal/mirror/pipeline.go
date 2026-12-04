package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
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

// ErrNoInventory means discovery has not produced an inventory file for a
// kind yet, so there is nothing to say about what should be backed up.
var ErrNoInventory = errors.New("inventory not found")

// dispatchJobs feeds the inventory of one kind to the worker pool and
// closes jobs when done.
//
// Discovery always writes the inventory file, even for an account with no
// repositories, so a missing file always means `gitback discover` has not
// run. That is an error, not an empty backup: if it were treated as "zero
// repos, success", sync would exit 0, overwrite mirrors.json with nothing,
// and the run would look healthy while backing up nothing. Returning the
// error also stops Sync before it saves state, so the record of the last
// real sync survives. An inventory that exists but lists no repos is a
// different case: it is a legitimate result of discovery and only warns.
func (e *Engine) dispatchJobs(ctx context.Context, kind domain.Kind, jobs chan<- domain.Repo) error {

	defer close(jobs)

	inventoryFile := e.paths.Inventory(kind)
	noun := kindNoun(kind)

	repos, err := store.ReadInventory(inventoryFile, kind)

	if err != nil {

		if os.IsNotExist(err) {

			e.logger.Emit(
				logging.Events.Inventory.Missing,
				logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
			)

			return fmt.Errorf(
				"%s %w at %s: run `gitback discover` first",
				strings.ToLower(noun), ErrNoInventory, inventoryFile,
			)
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
