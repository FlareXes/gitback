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

// syncAll mirrors every repo in jobs with one pool of workers and returns
// the outcomes sorted into repositories and gists.
//
// There is one pool for both kinds, and jobs are queued repositories first,
// then gists. With a pool per kind, the gists could not start until the
// slowest repository finished, so with 3 workers one huge clone left 2
// idle for as long as it ran. Sharing the pool lets those workers move on
// to the gists. Repositories still go first because they are what matters
// most if the run is interrupted.
//
// Which jobs there are is decided before this runs (loadJobs), so the pool
// has nothing left to fail on except the syncing itself.
func (e *Engine) syncAll(ctx context.Context, repos []domain.Repo) (repositories, gists []domain.Outcome) {

	jobs := make(chan domain.Repo)
	results := make(chan domain.Outcome)

	var wg sync.WaitGroup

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

	go func() {
		defer close(jobs)
		e.dispatchJobs(ctx, repos, jobs)
	}()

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
// sync, repositories first. Both inventories are read before any syncing
// starts, so a missing or unreadable one fails the run at once, instead of
// after an hour of repositories whose results would then be thrown away.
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

// reportOutcome tells the person how one mirror ended: the running count for
// everything, and a line of its own for a failure. Successes were reported by
// the worker that knows what it did (cloned, updated, unchanged).
//
// A mirror that was only interrupted gets no line: after Ctrl+C there can be
// dozens, and the run's closing line already says it was interrupted.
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
// Discovery always writes the inventory file, even for an account with no
// repositories, so a missing file always means `gitback discover` has not
// run. That is an error, not an empty backup: if it were treated as "zero
// repos, success", sync would exit 0, overwrite mirrors.json with nothing,
// and the run would look healthy while backing up nothing. Returning the
// error also stops Sync before it saves state, so the record of the last
// real sync survives. An inventory that exists but lists no repos is a
// different case: it is a legitimate result of discovery and only warns.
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

		// If there's a different error reading the inventory, log it and return
		// Such as: permission denied, file corrupted, a line that is not a
		// valid clone URL.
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

		// Stop feeding new jobs once cancellation is requested (Ctrl+C or
		// a disk-full abort) — else every remaining repo gets dispatched
		// and fails near-instantly, flooding stdout and the log instead of
		// stopping promptly.
		if ctx.Err() != nil {
			break
		}

		jobs <- repo
	}
}

// completeRecord turns what the worker pool reported into the record of the
// whole inventory, which is what mirrors.json must hold.
//
// Two things go wrong when a run is interrupted, and both made the record
// look healthier than the backup was:
//
//   - Repos the pool never reached have no outcome, so they dropped out of
//     the file and nothing said they were not backed up. They are recorded
//     here as cancelled.
//   - "Interrupted" means "the mirror is not broken, the sync just did not
//     finish", which is only true when there is a mirror. A repo that was
//     cancelled before its first clone has nothing on disk, so it is
//     recorded as failed: it is not backed up, and `health` and `snapshot`
//     must not pass it as fine.
//
// A run that was not interrupted dispatched every repo, so it comes back
// unchanged.
func (e *Engine) completeRecord(repos []domain.Repo, repositories, gists []domain.Outcome) (recordedRepositories, recordedGists []domain.Outcome) {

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
// failures; see completeRecord.
func (e *Engine) failUnmirrored(byKey map[string]domain.Repo, outcomes []domain.Outcome) []domain.Outcome {

	for i, o := range outcomes {

		if o.LastSuccess || o.Cause != domain.CauseCancelled {
			continue
		}

		repo, ok := byKey[o.Key]
		if !ok {
			continue
		}

		// Only a mirror known to be missing counts as missing: a path that
		// cannot be read says nothing either way.
		if _, err := os.Stat(e.mirrorPath(repo)); !errors.Is(err, os.ErrNotExist) {
			continue
		}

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
