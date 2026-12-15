package mirror

import (
	"context"
	"fmt"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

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

	// abort stops the whole run with a cause. Set by Sync; nil when a
	// worker is exercised directly in a test.
	abort context.CancelCauseFunc
}

// New returns an engine ready to sync. It fails when there is no GitHub
// token: every git call needs one, so without it each repository would fail
// in turn and the run would only end after trying them all.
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

func (e *Engine) Sync(parent context.Context) error {

	// One full disk fails every worker the same way, so the first
	// worker to see it stops the run instead of letting N repos each
	// fail (and retry) separately. The others are then reported as
	// interrupted, exactly like Ctrl+C.
	ctx, abort := context.WithCancelCause(parent)
	defer abort(nil)
	e.abort = abort

	// Read the record of past integrity checks now and write it back on
	// every way out, so an interrupted run keeps the checks it finished.
	e.loadFsckLedger()
	defer e.saveFsckLedger()

	e.stats.reset()

	e.removeStaleAskPassScripts()

	e.progress.StageStarted(domain.StageSync)

	syncStartedAt := time.Now()

	// Decide what to sync first. Any problem with the inventories ends the
	// run here, before it has done anything or touched mirrors.json.
	repos, err := e.loadJobs()
	if err != nil {
		return err
	}

	// The ledger follows the inventory: a repository that is gone from it
	// (deleted upstream, renamed, access lost, or gist backup switched off)
	// has no business in fsck.json. Only after the inventory was read
	// successfully, so a failure to read it never empties the ledger.
	e.fsck.keepOnly(repos)

	repositories, gists := e.syncAll(ctx, repos)

	e.progress.StageFinished(domain.StageSync, e.syncResult(repositories, gists))

	// A run that was cut short did not complete a sync, so it must not
	// reset the clock `gitback health` checks. It keeps the finish time of
	// the last sync that did run to the end (none, if there never was one).
	// Read before the state is rewritten below.
	syncCompletedAt := time.Now()
	if ctx.Err() != nil {
		syncCompletedAt = e.lastCompletedSync()
	}

	// What is saved covers the whole inventory. What the person was shown
	// above is only what this run did.
	recordedRepositories, recordedGists := e.completeRecord(repos, repositories, gists)

	// Save each repo's outcome (success or failure) to mirrors.json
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

	// A disk-full abort is a failure, not an interruption: keep it
	// visible instead of letting it read as a plain cancellation.
	if cause := context.Cause(ctx); store.IsDiskFull(cause) {
		return fmt.Errorf("sync stopped: %w", cause)
	}

	// Surface cancellation after state is persisted, so the caller can
	// log this as an interruption, not a failure, without losing progress.
	if ctx.Err() != nil {
		return ctx.Err()
	}

	// The run completed; say so if some mirrors did not. State is saved and
	// the other mirrors are fine, so this is not an error to retry but a
	// result the caller must not mistake for a clean sync.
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

// summarizeOutcomes buckets outcomes into healthy/interrupted/failed using
// the same rule health.populateSyncStatus already uses (Cause ==
// CauseCancelled, not just !LastSuccess).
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
