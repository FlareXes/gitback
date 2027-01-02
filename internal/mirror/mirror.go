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
	"github.com/flarexes/gitback/internal/tools"
)

// reportChange tells the person that a mirror got new data.
func (e *Engine) reportChange(repo domain.Repo, change string) {
	e.progress.Emit(domain.Event{Kind: domain.EventMirrorChanged, Subject: repo.Key(), Text: change})
}

// mirrorPath is the absolute path of repo's mirror: the mirror root plus
// the path the repo itself says (domain.Repo.RelPath). Sync, quarantine and
// orphan detection all go through RelPath, so they cannot disagree about
// where a mirror lives.
func (e *Engine) mirrorPath(repo domain.Repo) string {
	return e.cfg.Mirrors().Live(repo)
}

// cloneMirror makes a new mirror of repo with `git clone --mirror`. It is used
// for a first sync and, through recoverCorruptMirror, to replace a corrupt
// mirror.
//
// It prepares an askpass script for credentials, clears any staging
// directory left by an earlier attempt, and clones into the staging path
// (the mirror path + ".tmp"). Only when git succeeds is the staging directory
// renamed into place, so a half-finished clone can never be mistaken for a
// mirror. A failed or cancelled clone removes its staging directory and is
// logged as failed or interrupted respectively. On success the mirror's fsck
// record is cleared, because the directory is new.
func (e *Engine) cloneMirror(ctx context.Context, repo domain.Repo) error {

	start := time.Now()

	target := e.mirrorPath(repo)
	e.logger.Emit(logging.Events.Mirror.CloneStarted, logging.WithRepo(repo))

	askPass, err := e.createAskPassScript()
	if err != nil {
		return fmt.Errorf("create askpass script in %s: %w", e.paths.TempDir, err)
	}

	// The script only reads the token from the environment, but it is
	// removed as soon as git is done with it.
	defer os.Remove(askPass)

	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {

		return fmt.Errorf(
			"create mirror directory %s: %w",
			filepath.Dir(target),
			err,
		)
	}

	staging := target + ".tmp"

	// git clone refuses a non-empty destination, so clear what an earlier
	// interrupted attempt left here.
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

		// A failed clone cannot be resumed in the same directory, so remove
		// it; the retry starts clean and failures do not pile up .tmp
		// directories.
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

	// git reported success, but check the directory is really there before
	// the rename depends on it. If it is not, this error carries git's own
	// output, which a bare "no such file or directory" from Rename would not.
	if _, statErr := os.Stat(staging); statErr != nil {
		return fmt.Errorf(
			"git reported success but no mirror was produced at %s (git output: %s): %w",
			staging,
			strings.TrimSpace(string(output)),
			statErr,
		)
	}

	// The only step that makes the mirror visible, and it is atomic.
	if err := os.Rename(staging, target); err != nil {
		return fmt.Errorf("activate cloned mirror: %w", err)
	}

	// This is a new directory. A "passed fsck" record from before describes
	// the old one (a recovery replaces a corrupt mirror), not this one.
	e.fsck.forget(repo.Key())

	e.logger.Emit(
		logging.Events.Mirror.CloneCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(time.Since(start)),
	)

	return nil
}

// cloneArgs is the git command that makes a new mirror of url at staging.
// "--" ends option parsing, so neither the URL nor the path can be taken for
// an option, whatever it looks like. ParseCloneURL has already validated the
// URL; this is a second layer.
func cloneArgs(url, staging string) []string {
	return []string{"clone", "--mirror", "--", url, staging}
}

// updateArgs is the git command that brings the mirror at target up to date
// from url.
// --prune is added only when sync.prune is set; without it, a branch deleted
// upstream stays in the mirror, which is what a backup usually wants.
//
// The address and what to fetch are given here, as for a clone, so the remotes
// in the mirror's config are not used. "--" ends option parsing.
func updateArgs(target, url string, prune bool) []string {
	args := []string{"-C", target, "fetch"}
	if prune {
		args = append(args, "--prune")
	}
	return append(args, "--", url, "+refs/*:refs/*")
}

// checkRemote returns an error if the mirror's own config would send an update
// of repo somewhere else, or change how git connects. Someone else may be able
// to write that file on a shared or removable disk.
func (e *Engine) checkRemote(ctx context.Context, repo domain.Repo) error {

	ask := func(args ...string) (string, error) {
		args = append([]string{"-C", e.mirrorPath(repo)}, args...)
		cmd := exec.CommandContext(ctx, tools.Path("git"), args...)
		cmd.Env = e.isolatedGitEnv()
		output, err := cmd.Output()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return strings.TrimSpace(string(output)), err
	}

	// An insteadOf rule swaps one address for another. This prints what git
	// makes of ours, and connects to nothing.
	want := e.remoteURL(repo)
	got, err := ask("ls-remote", "--get-url", want)
	if err != nil {
		return fmt.Errorf("check the mirror's address: %w", err)
	}
	if got != want {
		return fmt.Errorf("mirror not updated: its config redirects %q to %q", want, got)
	}

	// Certificate checks, trusted certificates and proxies are all http.*
	// settings. git never writes one itself, and the person's own are switched
	// off, so any that is set was added to the mirror. Exit status 1 means
	// there is none.
	got, err = ask("config", "--name-only", "--get-regexp", `^http\.`)
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the mirror's http settings: %w", err)
	}
	return fmt.Errorf("mirror not updated: remove these settings from its config: %s", strings.Join(strings.Fields(got), ", "))
}

// updateMirror brings an existing mirror up to date with `git fetch` (plus
// --prune when sync.prune is set) and records whether anything changed. It
// refuses a mirror whose config redirects it (checkRemote).
//
// It compares a fingerprint of all refs before and after the update, and
// counts the mirror as updated or unchanged in the run's statistics and in
// what is shown to the person. A failure is logged with its cause and
// returned; a cancellation is logged as an interruption, not a failure.
func (e *Engine) updateMirror(ctx context.Context, repo domain.Repo) error {
	start := time.Now()

	target := e.mirrorPath(repo)
	e.logger.Emit(logging.Events.Mirror.UpdateStarted, logging.WithRepo(repo))

	askPass, err := e.createAskPassScript()
	if err != nil {
		return fmt.Errorf("create askpass script in %s: %w", e.paths.TempDir, err)
	}

	defer os.Remove(askPass)

	// Fingerprint the refs on both sides of the update to learn whether it
	// changed anything.
	before := e.refsFingerprint(ctx, target)

	err = e.checkRemote(ctx, repo)
	if err == nil {
		_, err = e.runGit(
			ctx,
			repo,
			e.gitEnv(askPass),
			updateArgs(target, e.remoteURL(repo), e.cfg.Sync.Prune)...,
		)
	}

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

	// "Unchanged" is only reported when both fingerprints exist and match.
	// If either is missing the mirror is called updated: overstating
	// activity is the safer mistake.
	after := e.refsFingerprint(ctx, target)
	changed := before == "" || after == "" || before != after

	if changed {
		e.stats.updated.Add(1)
		e.reportChange(repo, domain.ChangeUpdated)
	} else {
		e.stats.unchanged.Add(1)
		e.progress.Emit(domain.Event{Kind: domain.EventMirrorUnchanged, Subject: repo.Key()})
	}

	e.logger.Emit(
		logging.Events.Mirror.UpdateCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(time.Since(start)),
		logging.WithDetails(map[string]any{"changed": changed}),
	)

	return nil
}

// refsFingerprint hashes every ref of the mirror at target together with the
// commit it points at. Two equal fingerprints mean an update brought nothing
// new. It returns "" if git could not list the refs.
//
// It reads local data only, so it is cheap next to the network update it
// surrounds.
func (e *Engine) refsFingerprint(ctx context.Context, target string) string {

	ctx, cancel := e.withGitTimeout(ctx)
	defer cancel()

	// The copy keeps gitSafetyArgs from being modified by append.
	cmd := exec.CommandContext(
		ctx,
		tools.Path("git"),
		append(append([]string{}, gitSafetyArgs...), "-C", target, "for-each-ref", "--format=%(objectname) %(refname)")...,
	)
	cmd.Env = e.isolatedGitEnv()
	cmd.WaitDelay = gitWaitDelay

	output, err := cmd.Output()
	if err != nil {
		return "" // callers treat "" as "unknown", never as "unchanged"
	}

	sum := sha256.Sum256(output)

	return hex.EncodeToString(sum[:])
}

// checkNotParent returns ErrMirrorCorrupt if git does not see a repository at
// target and uses one in a folder above it instead, such as a home directory
// kept in git. Everything after this would check and change that one.
//
// "." is git's answer when target itself is the repository. If git gives no
// answer it found no other repository either, and fsck says what is wrong.
func (e *Engine) checkNotParent(ctx context.Context, target string) error {

	cmd := exec.CommandContext(ctx, tools.Path("git"), "-C", target, "rev-parse", "--git-dir")
	cmd.Env = e.isolatedGitEnv()

	output, err := cmd.Output()
	if used := strings.TrimSpace(string(output)); err == nil && used != "." {
		return fmt.Errorf("%w: not a git repository (git found %s instead)", ErrMirrorCorrupt, used)
	}
	return nil
}

// refreshMirror brings the live mirror of repo up to date. It chooses the
// action from the state on disk:
//
//   - no mirror: clone it.
//   - a mirror that fails fsck as corrupt: move it to quarantine, clone a
//     fresh copy, verify it, then delete the quarantined one (recovery).
//   - a mirror that passes fsck, or whose check is not due yet: update it.
//
// An fsck that could not reach a verdict (git missing, out of memory) leaves
// the mirror alone and returns the error, because a healthy mirror must not
// be replaced over a problem that is not about the mirror. refreshMirror does
// not touch leftover quarantined copies; syncMirror does that once this
// succeeds.
func (e *Engine) refreshMirror(ctx context.Context, repo domain.Repo) error {

	target := e.mirrorPath(repo)

	if _, err := os.Stat(target); os.IsNotExist(err) {
		err := e.cloneMirror(ctx, repo)
		if err == nil {
			e.stats.cloned.Add(1)
			e.reportChange(repo, domain.ChangeCloned)
		}
		return err
	}

	// Check the existing mirror before updating it, since fetching into a
	// damaged repository can only make things worse.
	err := e.checkNotParent(ctx, target)
	if err == nil {
		err = e.fsckIfDue(ctx, repo)
	}
	if err != nil {

		if errors.Is(err, ErrMirrorCorrupt) {

			e.logger.Emit(
				logging.Events.Mirror.CorruptionDetected,
				logging.WithRepo(repo),
				logging.WithError(err),
				logging.WithCause(domain.CauseCorruption),
			)

			// Set the corrupt mirror aside. It is only deleted once a fresh
			// clone has been verified.
			quarantinePath, qerr := e.quarantineMirror(repo)
			if qerr != nil {
				return qerr
			}

			// Cancelled between quarantine and recovery: leave the copy in
			// quarantine for the next sync to resolve.
			if ctx.Err() != nil {
				e.logger.Emit(
					logging.Events.Mirror.RecoveryDeferred,
					logging.WithRepo(repo),
					logging.WithCause(domain.CauseCancelled),
				)
				return ctx.Err()
			}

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
			e.reportChange(repo, domain.ChangeRecovered)

			return nil
		}

		return err
	}

	err = e.updateMirror(ctx, repo)

	// A failed update makes the mirror suspect, so drop its "passed fsck"
	// record and the next sync checks it again. An interruption says nothing
	// about the mirror, so it does not count.
	if err != nil && !domain.IsCancelled(err) {
		e.fsck.forget(repo.Key())
	}

	return err
}

// syncMirror is the unit of work for one repository or gist (it is what the
// workers run): refreshMirror brings the mirror up to date, then any
// quarantined copies of it are removed. Quarantine holds only unresolved
// mirrors, and a mirror is resolved once its live copy is verified healthy,
// so the cleanup only happens after a successful refresh. It works the same
// for repositories and gists.
func (e *Engine) syncMirror(ctx context.Context, repo domain.Repo) error {

	if err := e.refreshMirror(ctx, repo); err != nil {
		return err
	}

	// Best effort: a mirror that synced is not made a failure by a problem
	// tidying quarantine.
	if err := e.cleanupQuarantine(repo); err != nil {
		e.logger.Emit(
			logging.Events.Mirror.QuarantineCleanupFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
		)
	}

	return nil
}

// recoverCorruptMirror replaces a mirror that is in quarantine with a fresh
// clone of the repository. It clones (cloneMirror, which stages and renames
// into place), runs fsck on the new mirror, and only then deletes the
// quarantined copy, so the damaged data is not thrown away until its
// replacement is proven good. If cloning or fsck fails, the quarantined copy
// stays for the next sync to try again. A failure to delete it is logged
// and does not fail the recovery.
func (e *Engine) recoverCorruptMirror(
	ctx context.Context,
	repo domain.Repo,
	quarantine string,
) error {

	// cloneMirror already clones to a staging path and renames on success,
	// so it is the "clone and activate" step. The fsck that follows is the
	// "verify".
	if err := e.cloneMirror(ctx, repo); err != nil {
		return err
	}

	if err := e.fsckMirror(ctx, repo); err != nil {
		return err
	}

	// The replacement is verified, so the quarantined copy has done its job.
	// Failing to remove it is logged only; the next sync retries.
	if err := os.RemoveAll(quarantine); err != nil {
		e.logger.Emit(
			logging.Events.Mirror.QuarantineCleanupFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
		)
	}

	return nil
}

// gitErrorMessage returns the most useful text after a failed git run, for
// logs, mirrors.json and the person's screen. If git ran, its own output
// explains the failure while the Go error is only "exit status 128", so the
// output is used. If git never started (say, a permission error on the
// binary) there is no output and the error itself is the message. It never
// returns an empty string.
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
