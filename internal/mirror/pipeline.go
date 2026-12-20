package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// syncAll mirrors every repo in repos with one pool of workers and returns
// the outcomes, split into repositories and gists. It is the part of a sync
// that runs concurrently: a producer queues the repos (dispatchJobs), the
// workers sync them (see worker), and this function collects their outcomes
// as they arrive, reporting progress for each (reportOutcome).
//
// Repositories and gists share one pool, queued repositories first. With a
// pool per kind, the gists could not start until the slowest repository
// finished, so with 3 workers one huge clone would leave 2 idle for as long
// as it ran. A shared pool lets them move on to the gists. Repositories go
// first because they matter most if the run is interrupted.
//
// The returned slices are in completion order, not inventory order.
func (e *Engine) syncAll(ctx context.Context, repos []domain.Repo) (repositories, gists []domain.Outcome) {

	jobs := make(chan domain.Repo)
	results := make(chan domain.Outcome)

	var wg sync.WaitGroup

	// Tests that build an Engine by hand leave syncRepo unset.
	syncRepo := e.syncRepo
	if syncRepo == nil {
		syncRepo = e.syncMirror
	}

	e.startWorkers(
		ctx,
		syncRepo,
		jobs,
		results,
		&wg,
	)

	// The producer closes jobs when it is done, which ends the workers.
	go func() {
		defer close(jobs)
		e.dispatchJobs(ctx, repos, jobs)
	}()

	// results closes only after every worker has finished, which ends the
	// loop below.
	go func() {
		wg.Wait()
		close(results)
	}()

	done := 0

	for result := range results {

		done++
		e.reportOutcome(result, done, len(repos))

		if result.Kind == domain.KindGist {
			gists = append(gists, result)
		} else {
			repositories = append(repositories, result)
		}
	}

	return repositories, gists
}

// loadJobs reads the inventory of each kind in use and returns the repos to
// sync, repositories first. Both are read before any syncing starts, so a
// missing or unreadable one fails the run at once instead of after an hour
// of repositories.
func (e *Engine) loadJobs() ([]domain.Repo, error) {

	repos, err := e.loadInventory(domain.KindRepository)
	if err != nil {
		return nil, err
	}

	if e.cfg.GitHub.BackupGists {

		gists, err := e.loadInventory(domain.KindGist)
		if err != nil {
			return nil, err
		}

		repos = append(repos, gists...)
	}

	return repos, nil
}

// kindNoun is how a kind is named in messages to a person.
func kindNoun(kind domain.Kind) string {
	if kind == domain.KindGist {
		return "Gist"
	}
	return "Repository"
}

// reportOutcome updates the running count, and prints a line for a failure.
// Successes are reported by the code that knows what happened (cloned,
// updated, unchanged).
//
// An interrupted mirror gets no line: after Ctrl+C there can be dozens, and
// the closing line already says the run was interrupted.
func (e *Engine) reportOutcome(outcome domain.Outcome, done, total int) {

	e.progress.Emit(domain.Event{
		Kind:    domain.EventWorking,
		Text:    fmt.Sprintf("syncing %d of %d", done, total),
		Subject: outcome.Key,
		Done:    done,
		Total:   total,
	})

	if outcome.LastSuccess || outcome.Cause == domain.CauseCancelled {
		return
	}

	e.progress.Emit(domain.Event{
		Kind:    domain.EventMirrorFailed,
		Subject: outcome.Key,
		Cause:   outcome.Cause,
		Text:    outcome.Error,
	})
}

// ErrNoInventory means discovery has not produced an inventory file for a
// kind yet, so there is nothing to say about what should be backed up.
var ErrNoInventory = errors.New("inventory not found")

// loadInventory reads the inventory of one kind.
//
// A missing file is an error. Discovery writes the file even for an account
// with no repositories, so a missing one means discovery has not run.
// Treating that as "zero repos, success" would make sync exit 0 and replace
// mirrors.json with an empty record, a run that looks healthy and backs up
// nothing. Failing here also stops Sync before it saves state, so the record
// of the last real sync survives.
//
// A file that exists but lists nothing is a valid result of discovery, and
// only warns.
func (e *Engine) loadInventory(kind domain.Kind) ([]domain.Repo, error) {

	inventoryFile := e.paths.Inventory(kind)
	noun := kindNoun(kind)

	repos, err := store.ReadInventory(inventoryFile, kind)

	if err != nil {

		if os.IsNotExist(err) {

			e.logger.Emit(
				logging.Events.Inventory.Missing,
				logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
			)

			return nil, fmt.Errorf(
				"%s %w at %s: run `gitback discover` first",
				strings.ToLower(noun), ErrNoInventory, inventoryFile,
			)
		}

		// Any other failure: permission denied, or a line that is not a valid
		// clone URL.
		e.logger.Emit(
			logging.Events.Inventory.ReadFailed,
			logging.WithError(err),
			logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
		)

		return nil, fmt.Errorf("read %s inventory %s: %w", kind, inventoryFile, err)
	}

	if len(repos) == 0 {

		e.logger.Emit(
			logging.Events.Inventory.Empty,
			logging.WithDetails(map[string]any{"inventory_file": inventoryFile}),
		)

		e.progress.Warnf("%s inventory empty. Run: gitback discover", strings.ToLower(noun))
	}

	return repos, nil
}

// dispatchJobs feeds repos to the worker pool in order. The caller closes
// jobs when this returns.
func (e *Engine) dispatchJobs(ctx context.Context, repos []domain.Repo, jobs chan<- domain.Repo) {

	for _, repo := range repos {

		// After cancellation (Ctrl+C or a disk-full abort), stop queueing.
		// Otherwise every remaining repo would be handed out and fail at
		// once, flooding the output and the log.
		if ctx.Err() != nil {
			break
		}

		jobs <- repo
	}
}

// completeRecord turns the pool's outcomes into the record of the whole
// inventory, which is what mirrors.json must hold: one Outcome for every repo
// in repos, whether or not the pool reached it. After an interruption the
// outcomes alone would make the backup look healthier than it is:
//
//   - A repo the pool never reached has no outcome. It is added here as
//     cancelled, so the file does not silently omit it.
//   - "Interrupted" means the mirror is intact and the sync just did not
//     finish. That is false for a repo with no mirror on disk yet, so
//     failUnmirrored turns it into a failure, which `health` and `snapshot`
//     do not accept as fine.
//
// A run that was not interrupted has an outcome for every repo and comes
// back unchanged.
func (e *Engine) completeRecord(repos []domain.Repo, repositories, gists []domain.Outcome) (recordedRepositories, recordedGists []domain.Outcome) {

	// Keys that already have an outcome.
	seen := make(map[string]bool, len(repos))
	for _, outcomes := range [][]domain.Outcome{repositories, gists} {
		for _, o := range outcomes {
			seen[o.Key] = true
		}
	}

	byKey := make(map[string]domain.Repo, len(repos))

	for _, repo := range repos {
		byKey[repo.Key()] = repo

		if seen[repo.Key()] {
			continue
		}

		outcome := domain.Outcome{
			Key:   repo.Key(),
			Kind:  repo.Kind,
			Cause: domain.CauseCancelled,
			Error: "not started: the run was interrupted",
		}

		if repo.Kind == domain.KindGist {
			gists = append(gists, outcome)
		} else {
			repositories = append(repositories, outcome)
		}
	}

	return e.failUnmirrored(byKey, repositories), e.failUnmirrored(byKey, gists)
}

// failUnmirrored rewrites cancelled outcomes whose mirror is not on disk as
// failures, with a message saying the first clone never happened and
// `gitback sync` will finish it (see completeRecord for why). It checks the
// disk only for outcomes that are cancelled, and it changes outcomes in
// place and returns the same slice.
func (e *Engine) failUnmirrored(byKey map[string]domain.Repo, outcomes []domain.Outcome) []domain.Outcome {

	for i, o := range outcomes {

		if o.LastSuccess || o.Cause != domain.CauseCancelled {
			continue
		}

		repo, ok := byKey[o.Key]
		if !ok {
			continue
		}

		// Only a path known not to exist counts as missing. A path that
		// cannot be read (permissions, say) says nothing, so it keeps the
		// cancelled status.
		if _, err := os.Stat(e.mirrorPath(repo)); !errors.Is(err, os.ErrNotExist) {
			continue
		}

		// Cause is cleared: an empty cause with an error means failed, not
		// cancelled.
		outcomes[i].Cause = ""
		outcomes[i].Error = "no mirror yet: the run was interrupted before it was cloned; run `gitback sync` to finish it"
	}

	return outcomes
}

// lastCompletedSync is when the sync recorded in mirrors.json finished, or
// the zero time when there is no record or it has no finish time.
func (e *Engine) lastCompletedSync() time.Time {

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil || state.SyncCompletedAt == "" {
		return time.Time{}
	}

	at, err := time.Parse(time.RFC3339, state.SyncCompletedAt)
	if err != nil {
		return time.Time{}
	}

	return at
}
