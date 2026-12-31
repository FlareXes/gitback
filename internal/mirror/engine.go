package mirror

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// Engine syncs the mirrors. Sync is its one operation; the fields below are
// the dependencies it runs against, several of which exist so tests can
// replace them.
type Engine struct {
	cfg    *config.Config
	paths  store.Paths
	logger *logging.Logger
	token  string

	// remoteURL is the URL git clones a repo from. It is always
	// repo.CloneURL() in real runs; tests replace it to clone from a
	// local directory instead of GitHub.
	remoteURL func(domain.Repo) string

	// protocols is git's GIT_ALLOW_PROTOCOL: which transports git may use.
	// GitBack only ever needs https. Tests that clone from a local path
	// widen it.
	protocols string

	// timeout overrides the per-command git limit from the config. Zero
	// means use sync.git_timeout_minutes; tests set it to milliseconds.
	timeout time.Duration

	// retryWait is the backoff unit between git attempts (attempt n waits
	// n times this). Tests shorten it.
	retryWait time.Duration

	// now is the clock, replaced in tests.
	now func() time.Time

	// progress receives the lines shown to the person running the sync.
	// Nil discards them.
	progress domain.Progress

	// stats counts what this run did to the mirrors that succeeded.
	stats syncStats

	// syncRepo brings one mirror up to date. It is syncMirror, and a field
	// only so tests can stand in for the git work and watch the pool.
	syncRepo SyncFunc

	// fsck is the record of when each mirror last passed `git fsck`. See
	// fsckLedger. Never nil.
	fsck *fsckLedger

	// fsckRules are the options fsckRuleArgs worked out, once.
	fsckRules     []string
	fsckRulesOnce sync.Once

	// abort stops the whole run with a cause. Set by Sync; nil when a
	// worker is exercised directly in a test.
	abort context.CancelCauseFunc
}

// New returns an engine ready to sync, with its production settings: clone
// URLs from the repo, https as the only git transport, and a 5 second retry
// backoff unit. The GitHub token is read here (GITBACK_TOKEN first, then the
// token file) and kept in memory for the run.
//
// New fails when there is no token. Every git call needs one, so without it
// each repository would fail in turn and the run would only end after
// trying them all.
func New(cfg *config.Config, paths store.Paths, logger *logging.Logger, progress domain.Progress) (*Engine, error) {

	token, err := config.ReadToken(paths, logger)
	if err != nil {
		return nil, fmt.Errorf("read github token: %w", err)
	}

	e := &Engine{
		cfg:    cfg,
		paths:  paths,
		logger: logger,
		token:  token,

		remoteURL: domain.Repo.CloneURL,
		protocols: "https",
		retryWait: 5 * time.Second,
		now:       time.Now,
		progress:  progress,
		fsck:      newFsckLedger(),
	}

	e.syncRepo = e.syncMirror

	return e, nil
}

// Sync brings every mirror in the inventory up to date and records the result
// in mirrors.json. For each repository it clones a missing mirror, repairs a
// corrupt one, or fetches new data into a healthy one (refreshMirror), using
// a pool of sync.workers goroutines.
//
// The steps are: read the inventories, run the pool, save mirrors.json and
// the fsck ledger, log a summary, then decide the result:
//
//   - nil: every mirror succeeded.
//   - *domain.PartialError: the run finished but some mirrors failed.
//   - the cancellation error: Ctrl+C or SIGTERM; progress up to then is saved.
//   - an error wrapping a disk-full cause: the first worker to hit a full
//     disk stopped the whole run.
//   - any other error: the inventories could not be read, or the state could
//     not be saved.
//
// mirrors.json is written on every outcome except an unreadable inventory,
// so a failed or interrupted run is still visible to `gitback health`.
func (e *Engine) Sync(parent context.Context) error {

	// A full disk fails every worker the same way. Cancelling with a cause
	// lets the first worker that sees it stop the run, instead of every
	// remaining repo failing and retrying on its own. The others are then
	// reported as interrupted, like after Ctrl+C.
	ctx, abort := context.WithCancelCause(parent)
	defer abort(nil)
	e.abort = abort

	// The fsck record is loaded now and saved on every way out, so an
	// interrupted run keeps the checks it already finished.
	e.loadFsckLedger()
	defer e.saveFsckLedger()

	e.stats.reset()

	// A run killed by SIGKILL cannot clean up its askpass script, which
	// holds no secret but would accumulate; clear any left by earlier runs.
	e.removeStaleAskPassScripts()

	e.progress.StageStarted(domain.StageSync)

	syncStartedAt := time.Now()

	// A problem with the inventories ends the run here, before any mirror
	// or mirrors.json has been touched.
	repos, err := e.loadJobs()
	if err != nil {
		return err
	}

	// Drop ledger entries for repositories no longer in the inventory
	// (deleted, renamed, access lost, gists switched off). This comes after
	// the inventory was read successfully, so a read failure never empties
	// the ledger.
	e.fsck.keepOnly(repos)

	repositories, gists := e.syncAll(ctx, repos)

	e.progress.StageFinished(domain.StageSync, e.syncResult(repositories, gists))

	// A cancelled run did not complete a sync, so it must not reset the
	// "last sync" time that `gitback health` checks. It keeps the previous
	// completion time (zero if there never was one). This has to be read
	// before SaveMirrors overwrites the file below.
	syncCompletedAt := time.Now()
	if ctx.Err() != nil {
		syncCompletedAt = e.lastCompletedSync()
	}

	// The saved record covers the whole inventory, including mirrors this run
	// never reached; the summary shown above covers only what this run did.
	recordedRepositories, recordedGists := e.completeRecord(repos, repositories, gists)

	if err := store.SaveMirrors(
		e.paths.MirrorsStateFile,
		syncStartedAt,
		syncCompletedAt,
		recordedRepositories,
		recordedGists,
	); err != nil {

		e.logger.Emit(logging.Events.Mirror.StateSaveFailed, logging.WithError(err))

		return err
	}

	e.logSyncSummary(syncStartedAt, repositories, gists)

	// Checked before ctx.Err(): a disk-full abort also cancels the context,
	// and must be reported as the failure it is, not as a plain interruption.
	if cause := context.Cause(ctx); store.IsDiskFull(cause) {
		return fmt.Errorf("sync stopped: %w", cause)
	}

	// Returned only after the state is saved, so an interruption loses no
	// progress.
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// The run completed but some mirrors failed. Nothing is wrong with the
	// run itself, so this is a result (exit status 2), not an error to retry.
	_, _, repoFailed := summarizeOutcomes(repositories)
	_, _, gistFailed := summarizeOutcomes(gists)
	if failed := repoFailed + gistFailed; failed > 0 {
		return &domain.PartialError{
			Summary: fmt.Sprintf("sync finished but %s failed; run `gitback health` for details", domain.Count(failed, "mirror", "mirrors")),
			Failed:  failed,
		}
	}

	return nil
}

// syncResult is the one-line summary of a sync for the person:
// "78 mirrors · 1 cloned · 2 updated · 74 unchanged · 1 failed".
func (e *Engine) syncResult(repositories, gists []domain.Outcome) string {

	_, _, repoFailed := summarizeOutcomes(repositories)
	_, _, gistFailed := summarizeOutcomes(gists)

	return fmt.Sprintf(
		"%s · %s · %d failed",
		domain.Count(len(repositories)+len(gists), "mirror", "mirrors"),
		e.stats.describe(),
		repoFailed+gistFailed,
	)
}

// logSyncSummary writes the run's totals to the log as one structured entry:
// per kind, how many mirrors are healthy, interrupted and failed, plus how
// many were cloned, updated, unchanged and recovered. syncResult is the
// one-line version shown to the person; this one is for later analysis.
func (e *Engine) logSyncSummary(
	syncStartedAt time.Time,
	repositories []domain.Outcome,
	gists []domain.Outcome,
) {
	repoHealthy, repoInterrupted, repoFailed := summarizeOutcomes(repositories)
	gistHealthy, gistInterrupted, gistFailed := summarizeOutcomes(gists)

	e.logger.Emit(
		logging.Events.Sync.Summary,
		logging.WithDuration(time.Since(syncStartedAt)),
		logging.WithDetails(map[string]any{
			"repositories_total":       len(repositories),
			"repositories_healthy":     repoHealthy,
			"repositories_interrupted": repoInterrupted,
			"repositories_failed":      repoFailed,

			"gists_enabled":     e.cfg.GitHub.BackupGists,
			"gists_total":       len(gists),
			"gists_healthy":     gistHealthy,
			"gists_interrupted": gistInterrupted,
			"gists_failed":      gistFailed,

			"mirrors_cloned":    e.stats.cloned.Load(),
			"mirrors_updated":   e.stats.updated.Load(),
			"mirrors_unchanged": e.stats.unchanged.Load(),
			"mirrors_recovered": e.stats.recovered.Load(),
		}),
	)
}

// summarizeOutcomes counts outcomes as healthy, interrupted or failed. An
// outcome that is not a success is only "failed" if it was not cancelled;
// health applies the same rule, so both report the same numbers.
func summarizeOutcomes(outcomes []domain.Outcome) (healthy, interrupted, failed int) {
	for _, o := range outcomes {
		switch {
		case o.LastSuccess:
			healthy++
		case o.Cause == domain.CauseCancelled:
			interrupted++
		default:
			failed++
		}
	}
	return
}
