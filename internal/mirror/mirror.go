package mirror

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
)

// reportSyncSummary tells the person how many mirrors of one kind synced.
func reportSyncSummary(progress domain.Progress, label string, outcomes []domain.Outcome) {

	var failed []string
	var healthy int

	for _, outcome := range outcomes {

		if outcome.LastSuccess {
			healthy++
			continue
		}

		failed = append(failed, outcome.Key)
	}

	progress.Line("")
	progress.Line(label)

	progress.Linef("  Total:   %d", len(outcomes))
	progress.Linef("  Healthy: %d", healthy)
	progress.Linef("  Failed:  %d", len(failed))

	if len(failed) > 0 {

		progress.Line("")
		progress.Line("  Failed:")

		for _, key := range failed {
			progress.Linef("    - %s", key)
		}
	}
}

// mirrorPath is the absolute path of repo's mirror: the mirror root plus
// the path the repo itself says (domain.Repo.RelPath). Sync, quarantine and
// orphan detection all go through RelPath, so they cannot disagree about
// where a mirror lives.
func (e *Engine) mirrorPath(repo domain.Repo) string {
	return e.cfg.Mirrors().Live(repo)
}

// cloneMirror clones repo into its mirror path.
//
// The clone is written to a staging path (the mirror path + ".tmp") and only
// renamed into place once it completes successfully.
func (e *Engine) cloneMirror(ctx context.Context, repo domain.Repo) error {

	start := time.Now()

	target := e.mirrorPath(repo)
	e.logger.Emit(logging.Events.Mirror.CloneStarted, logging.WithRepo(repo))

	askPass, err := e.createAskPassScript()
	if err != nil {
		return fmt.Errorf("create askpass script in %s: %w", e.paths.TempDir, err)
	}

	defer os.Remove(askPass)

	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {

		return fmt.Errorf(
			"create mirror directory %s: %w",
			filepath.Dir(target),
			err,
		)
	}

	staging := target + ".tmp"

	// Remove any stale staging directory (.tmp) left by a previous interrupted
	// clone attempt at this same path.
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("remove stale staging directory %s: %w", staging, err)
	}

	output, err := e.runGit(
		ctx,
		repo,
		e.gitEnv(askPass),

		cloneArgs(e.remoteURL(repo), staging)...,
	)

	if err != nil {

		// Whatever partial state the clone left in staging is not
		// useful — a git clone that failed partway through cannot be
		// resumed by retrying against the same directory. Clean it up
		// so the next attempt starts from nothing rather than
		// accumulating .tmp directories with every failed attempt.
		_ = os.RemoveAll(staging)

		if domain.IsCancelled(err) {
			e.logger.Emit(
				logging.Events.Mirror.CloneInterrupted,
				logging.WithRepo(repo),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		e.logger.Emit(
			logging.Events.Mirror.CloneFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
			logging.WithCause(causeOf(err)),
		)
		return err
	}

	// runGit reporting success is not, by itself, proof staging exists on
	// disk — verify directly before the rename depends on it. Surfacing a
	// clear error here, with git's own output attached, is far more useful
	// for diagnosis than letting a missing staging directory show up later
	// as an opaque os.Rename "no such file or directory".
	if _, statErr := os.Stat(staging); statErr != nil {
		return fmt.Errorf(
			"git reported success but no mirror was produced at %s (git output: %s): %w",
			staging,
			strings.TrimSpace(string(output)),
			statErr,
		)
	}

	// The clone completed fully — activate it.
	if err := os.Rename(staging, target); err != nil {
		return fmt.Errorf("activate cloned mirror: %w", err)
	}

	// This is a different directory from the one any earlier check looked
	// at, so an old "passed" record no longer describes it.
	e.fsck.forget(repo.Key())

	e.logger.Emit(
		logging.Events.Mirror.CloneCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(time.Since(start)),
	)

	return nil
}

// cloneArgs is the git command that makes a new mirror of url at staging.
// The "--" means nothing after it can be read as an option, whatever the URL
// or path looks like. The URL has already been checked by ParseCloneURL, so
// this is a second lock on the same door.
func cloneArgs(url, staging string) []string {
	return []string{"clone", "--mirror", "--", url, staging}
}

// updateArgs is the git command that brings the mirror at target up to date.
// --prune is added only when the person asked for mirrors that follow upstream
// deletions (config: sync.prune).
func updateArgs(target string, prune bool) []string {
	args := []string{"-C", target, "remote", "update"}
	if prune {
		args = append(args, "--prune")
	}
	return args
}

func (e *Engine) updateMirror(ctx context.Context, repo domain.Repo) error {
	start := time.Now()

	target := e.mirrorPath(repo)
	e.logger.Emit(logging.Events.Mirror.UpdateStarted, logging.WithRepo(repo))

	askPass, err := e.createAskPassScript()
	if err != nil {
		return fmt.Errorf("create askpass script in %s: %w", e.paths.TempDir, err)
	}

	defer os.Remove(askPass)

	before := e.refsFingerprint(ctx, target)

	_, err = e.runGit(
		ctx,
		repo,
		e.gitEnv(askPass),
		updateArgs(target, e.cfg.Sync.Prune)...,
	)

	if err != nil {

		if domain.IsCancelled(err) {
			e.logger.Emit(
				logging.Events.Mirror.UpdateInterrupted,
				logging.WithRepo(repo),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		e.logger.Emit(
			logging.Events.Mirror.UpdateFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
			logging.WithCause(causeOf(err)),
		)

		return err
	}

	// "Unchanged" is a claim, so it needs both fingerprints and them being
	// equal. If either could not be taken, say "updated": a count that
	// overstates activity is better than one that hides a change.
	after := e.refsFingerprint(ctx, target)
	changed := before == "" || after == "" || before != after

	if changed {
		e.stats.updated.Add(1)
	} else {
		e.stats.unchanged.Add(1)
	}

	e.logger.Emit(
		logging.Events.Mirror.UpdateCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(time.Since(start)),
		logging.WithDetails(map[string]any{"changed": changed}),
	)

	return nil
}

// refsFingerprint summarises every ref (branch, tag, ...) of the mirror at
// target and the commit each points at. Two equal fingerprints mean the
// update brought nothing new, which is how a sync tells "updated" from
// "unchanged". It returns "" if git could not list the refs.
//
// It reads local data only, so it is cheap next to the network update it
// brackets.
func (e *Engine) refsFingerprint(ctx context.Context, target string) string {

	ctx, cancel := e.withGitTimeout(ctx)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		"git",
		append(append([]string{}, gitSafetyArgs...), "-C", target, "for-each-ref", "--format=%(objectname) %(refname)")...,
	)
	cmd.Env = e.isolatedGitEnv()
	cmd.WaitDelay = gitWaitDelay

	output, err := cmd.Output()
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(output)

	return hex.EncodeToString(sum[:])
}

// refreshMirror brings the live mirror of repo up to date: it clones a
// missing mirror, recovers a corrupt one (quarantine, fresh clone, swap),
// or updates a healthy one. It does not touch leftover quarantined
// copies; syncMirror does that once this succeeds.
func (e *Engine) refreshMirror(ctx context.Context, repo domain.Repo) error {

	target := e.mirrorPath(repo)

	// Clone if the mirror doesn't exist.
	if _, err := os.Stat(target); os.IsNotExist(err) {
		err := e.cloneMirror(ctx, repo)
		if err == nil {
			e.stats.cloned.Add(1)
		}
		return err
	}

	// Validate the existing mirror before attempting to update it.
	if err := e.fsckIfDue(ctx, repo); err != nil {

		// Corrupt mirrors cannot be updated; return error for retry logic.
		if errors.Is(err, ErrMirrorCorrupt) {

			// Log the corruption event.
			e.logger.Emit(
				logging.Events.Mirror.CorruptionDetected,
				logging.WithRepo(repo),
				logging.WithCause(domain.CauseCorruption),
			)

			// Quarantine the corrupt mirror.
			quarantinePath, qerr := e.quarantineMirror(repo)
			if qerr != nil {
				return qerr
			}

			if ctx.Err() != nil {
				e.logger.Emit(
					logging.Events.Mirror.RecoveryDeferred,
					logging.WithRepo(repo),
					logging.WithCause(domain.CauseCancelled),
				)
				return ctx.Err()
			}

			// Try to recover the corrupt mirror.
			if rerr := e.recoverCorruptMirror(ctx, repo, quarantinePath); rerr != nil {

				if domain.IsCancelled(rerr) {
					e.logger.Emit(
						logging.Events.Mirror.RecoveryInterrupted,
						logging.WithRepo(repo),
						logging.WithCause(domain.CauseCancelled),
					)
					return rerr
				}

				e.logger.Emit(
					logging.Events.Mirror.RecoveryFailed,
					logging.WithRepo(repo),
					logging.WithError(rerr),
				)

				return rerr
			}

			e.logger.Emit(logging.Events.Mirror.RecoverySucceeded, logging.WithRepo(repo))
			e.stats.recovered.Add(1)

			return nil
		}

		return err
	}

	// Update the existing mirror.
	err := e.updateMirror(ctx, repo)

	// A mirror whose update failed is the one worth looking at, so make it
	// due for a check at the next sync even if it passed one recently. An
	// interruption says nothing about the mirror, so that does not count.
	if err != nil && !domain.IsCancelled(err) {
		e.fsck.forget(repo.Key())
	}

	return err
}

// syncMirror brings the mirror of repo up to date, then clears any
// quarantined copies of it. It works the same for repositories and gists.
//
// The rule is that quarantine holds only unresolved mirrors, and a
// mirror is resolved once its live copy is verified healthy.
func (e *Engine) syncMirror(ctx context.Context, repo domain.Repo) error {

	if err := e.refreshMirror(ctx, repo); err != nil {
		return err
	}

	// Best-effort: failing to tidy quarantine must not turn a mirror
	// that synced successfully into a failed one.
	if err := e.cleanupQuarantine(repo); err != nil {
		e.logger.Emit(
			logging.Events.Mirror.QuarantineCleanupFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
		)
	}

	return nil
}

// recoverCorruptMirror clones a fresh mirror, validates it, and atomically replaces
// the active mirror. The quarantined mirror is removed only after the
// replacement has been verified.
func (e *Engine) recoverCorruptMirror(
	ctx context.Context,
	repo domain.Repo,
	quarantine string,
) error {

	// cloneMirror already stages to <mirror path>.tmp and only renames into
	// place on success, so recovery's "clone fresh, verify, activate"
	// need is met by cloneMirror + fsckMirror directly.
	if err := e.cloneMirror(ctx, repo); err != nil {
		return err
	}

	if err := e.fsckMirror(ctx, repo); err != nil {
		return err
	}

	// Remove the quarantined mirror after successful replacement.
	if err := os.RemoveAll(quarantine); err != nil {
		e.logger.Emit(
			logging.Events.Mirror.QuarantineCleanupFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
		)
	}

	return nil
}

// gitErrorMessage picks the most useful diagnostic text available after
// a failed runGit call. When git ran and exited non-zero, output holds
// git's actual stderr/stdout text and err is just an *exec.ExitError
// carrying an exit code with no message — so output is preferred. When
// the process never started at all (e.g. permission denied on the git
// binary), output is empty and err itself carries the real message, so
// that's used as the fallback.
func gitErrorMessage(output []byte, err error) string {

	msg := strings.TrimSpace(string(output))

	if msg != "" {
		return msg
	}

	if err != nil {
		return err.Error()
	}

	return "unknown error"
}
