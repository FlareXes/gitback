package mirror

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
)

// ErrMirrorCorrupt means git fsck ran, looked at the mirror and found it
// damaged. Only this error makes GitBack quarantine a mirror.
var ErrMirrorCorrupt = errors.New("mirror is corrupt")

// ErrMirrorUnverifiable means fsck could not give a verdict: git is missing,
// the process was killed, or the environment refused (ownership, permissions,
// memory). That says nothing about the mirror, so the mirror is left alone
// and the sync is reported as failed.
//
// Quarantining on this error would move a healthy mirror aside and replace it
// with a fresh clone, over a problem that has nothing to do with the mirror.
var ErrMirrorUnverifiable = errors.New("mirror could not be verified")

// environmentMarkers are phrases git prints when it fails because of the
// machine it runs on rather than the repository it was asked to check.
// Matched case-insensitively against fsck's output.
var environmentMarkers = []string{
	"dubious ownership",
	"permission denied",
	"no space left",
	"out of memory",
	"cannot allocate memory",
	"unable to create thread",
	"resource temporarily unavailable",
}

// classifyFsckFailure decides what a failed `git fsck` means. err is what
// running the command returned and output is everything it printed. The
// result wraps either ErrMirrorCorrupt or ErrMirrorUnverifiable.
//
// The rule: fsck is only evidence of corruption when it ran, exited normally
// with a failure status, and did not blame its environment. Anything else
// (could not start, killed by a signal, an environment message) is
// unverifiable. It is a pure function so each case can be tested.
func classifyFsckFailure(err error, output string) error {

	detail := strings.TrimSpace(output)
	if detail == "" {
		// fsck can exit non-zero with no output at all; fall back to the
		// exit error itself.
		detail = err.Error()
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		// git could not be started at all (not installed, not executable).
		return fmt.Errorf("%w: %s", ErrMirrorUnverifiable, detail)
	}

	if exitErr.ExitCode() < 0 {
		// Killed by a signal, typically the out-of-memory killer.
		return fmt.Errorf("%w: git fsck was killed (%v)", ErrMirrorUnverifiable, err)
	}

	lower := strings.ToLower(output)
	for _, marker := range environmentMarkers {
		if strings.Contains(lower, marker) {
			return fmt.Errorf("%w: %s", ErrMirrorUnverifiable, detail)
		}
	}

	return fmt.Errorf("%w: %s", ErrMirrorCorrupt, detail)
}

func (e *Engine) validateMirror(ctx context.Context, repo domain.Repo) error {

	target := e.mirrorPath(repo)
	started := e.now()
	e.logger.Emit(logging.Events.Mirror.FsckStarted, logging.WithRepo(repo))

	ctx, cancel := e.withGitTimeout(ctx)
	defer cancel()

	fsck := exec.CommandContext(
		ctx,
		"git",
		append(append([]string{}, gitSafetyArgs...), "-C", target, "fsck", "--no-dangling")...,
	)
	fsck.Env = e.isolatedGitEnv()
	fsck.WaitDelay = gitWaitDelay

	output, err := fsck.CombinedOutput()
	if err != nil {

		// A canceled context kills fsck mid-check, which looks identical
		// to real corruption (non-zero exit). Without this check, an
		// interrupted but perfectly healthy mirror would be quarantined
		// for no reason.
		if domain.IsCancelled(err) {
			e.logger.Emit(
				logging.Events.Mirror.FsckInterrupted,
				logging.WithRepo(repo),
				logging.WithCause(domain.CauseCancelled),
				logging.WithDuration(e.now().Sub(started)),
			)
			return err
		}

		verdict := classifyFsckFailure(err, string(output))

		// No verdict of "good", so the old one no longer stands.
		e.fsck.forget(repo.Key())

		if errors.Is(verdict, ErrMirrorUnverifiable) {
			e.logger.Emit(
				logging.Events.Mirror.FsckUnverified,
				logging.WithRepo(repo),
				logging.WithError(verdict),
				logging.WithDuration(e.now().Sub(started)),
			)
			return verdict
		}

		e.logger.Emit(
			logging.Events.Mirror.FsckFailed,
			logging.WithRepo(repo),
			logging.WithError(verdict),
			logging.WithCause(domain.CauseCorruption),
			logging.WithDuration(e.now().Sub(started)),
		)

		return verdict
	}

	e.fsck.passed(repo.Key(), e.now())

	e.logger.Emit(
		logging.Events.Mirror.FsckCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(e.now().Sub(started)),
	)

	return nil
}
