// internal/mirror/gist.go

package mirror

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/state"
)

func (e *Engine) gistMirrorPath(gistURL string) string {
	return filepath.Join(e.cfg.Storage.MirrorRoot, gistRelPath(gistURL))
}

func (e *Engine) syncGist(ctx context.Context, gistURL string) error {

	return e.syncMirror(
		ctx,
		gistURL,
		e.gistMirrorPath(gistURL),
	)
}

func (e *Engine) syncGists(ctx context.Context) ([]state.Asset, error) {

	jobs := make(chan string)
	results := make(chan state.Asset)

	var wg sync.WaitGroup

	e.startWorkers(
		ctx,
		e.syncGist,
		jobs,
		results,
		&wg,
	)

	dispatchErr := make(chan error, 1)

	go func() {
		dispatchErr <- e.dispatchGistJobs(
			ctx,
			jobs,
		)
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	var gists []state.Asset

	for result := range results {

		gists = append(
			gists,
			result,
		)
	}

	if err := <-dispatchErr; err != nil {
		return nil, err
	}

	return gists, nil
}

// dispatchGistJobs feeds the gist inventory to the worker pool. Same
// rule as dispatchRepositoryJobs: a missing inventory file just means
// discovery hasn't run yet, but any other read failure must propagate
// rather than being silently treated as "zero gists to sync".
func (e *Engine) dispatchGistJobs(ctx context.Context, jobs chan<- string) error {

	defer close(jobs)

	gists, err := state.ReadInventory(e.layout.GistInventoryFile)

	if err != nil {

		// If inventory file doesn't exist, return early
		if os.IsNotExist(err) {

			e.logger.Emit(
				logging.Events.Inventory.Missing,
				logging.WithDetails(map[string]any{"inventory_file": e.layout.GistInventoryFile}),
			)

			fmt.Println(
				"[WARN] Gist inventory missing. Run: gitback discover",
			)

			return nil
		}

		// If there's a different error reading the inventory, log it and return
		// Such as: permission denied, file corrupted, etc.
		e.logger.Emit(
			logging.Events.Inventory.ReadFailed,
			logging.WithError(err),
			logging.WithDetails(map[string]any{"inventory_file": e.layout.GistInventoryFile}),
		)

		return fmt.Errorf(
			"read gist inventory %s: %w",
			e.layout.GistInventoryFile,
			err,
		)
	}

	if len(gists) == 0 {

		e.logger.Emit(
			logging.Events.Inventory.Empty,
			logging.WithDetails(map[string]any{"inventory_file": e.layout.GistInventoryFile}),
		)

		fmt.Println(
			"[WARN] Gist inventory empty. Run: gitback discover",
		)

		return nil
	}

	for _, gist := range gists {

		// Same guard as dispatchRepositoryJobs: once the run is
		// cancelled (Ctrl+C or a disk-full abort), stop feeding jobs
		// instead of flushing the rest of the inventory through workers
		// that fail instantly.
		if ctx.Err() != nil {
			break
		}

		fmt.Printf("[GIST] %s\n", assetName(gist))

		jobs <- gist
	}

	return nil
}
