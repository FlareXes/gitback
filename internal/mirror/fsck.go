package mirror

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/tools"
)

// ErrMirrorCorrupt means git fsck ran, examined the mirror and found it
// damaged. It is the only verdict that makes GitBack quarantine a mirror.
var ErrMirrorCorrupt = errors.New("mirror is corrupt")

// ErrMirrorUnverifiable means fsck could not give a verdict: git is missing,
// the process was killed, or the environment refused (ownership, permissions,
// memory). That says nothing about the mirror, so it is left alone and the
// sync is reported as failed.
//
// The two errors are kept apart because quarantining on this one would
// replace a healthy mirror with a fresh clone over a problem that has
// nothing to do with it.
var ErrMirrorUnverifiable = errors.New("mirror could not be verified")

// environmentMarkers are phrases git prints when it fails because of the
// machine it runs on, not the repository it was checking. They are matched
// case-insensitively against fsck's output.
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
// fsck is only evidence of corruption when it ran, exited with a failure
// status of its own, and did not blame its environment. Anything else (could
// not start, killed by a signal, an environment message) is unverifiable.
// It is a pure function so each case can be tested.
func classifyFsckFailure(err error, output string) error {

	detail := strings.TrimSpace(output)
	if detail == "" {
		// An empty message would make a useless error, so fall back to the
		// error from running the command.
		detail = err.Error()
	}

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		// git could not be started at all (not installed, not executable).
		return fmt.Errorf("%w: %s", ErrMirrorUnverifiable, detail)
	}

	// Go reports -1 when the process was ended by a signal.
	if exitErr.ExitCode() < 0 {
		// Typically the kernel's out-of-memory killer.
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

// fsckWarnings returns the warnings in the output of a `git fsck` that
// passed. They only go to the log: whether the mirror is intact is decided by
// fsck's result, never by this text.
func fsckWarnings(output string) []string {

	var warnings []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "warning") {
			warnings = append(warnings, line)
		}
	}

	return warnings
}

// fsckMirror checks the integrity of repo's mirror by running `git fsck`
// against it, under the same per-command timeout as other git calls. It
// returns:
//
//   - nil if the mirror is intact, even if upstream wrote some objects badly
//     (see formatRules). The pass is recorded in the fsck ledger with the
//     current time.
//   - an error wrapping ErrMirrorCorrupt if fsck found damage. The caller
//     quarantines the mirror.
//   - an error wrapping ErrMirrorUnverifiable if fsck could not give a
//     verdict (see classifyFsckFailure). The mirror is left alone.
//   - the cancellation error if the run was interrupted mid-check.
//
// Any failure removes the mirror's "passed" record, and every outcome is
// logged.
func (e *Engine) fsckMirror(ctx context.Context, repo domain.Repo) error {

	target := e.mirrorPath(repo)
	started := e.now()
	e.logger.Emit(logging.Events.Mirror.FsckStarted, logging.WithRepo(repo))

	ctx, cancel := e.withGitTimeout(ctx)
	defer cancel()

	// --no-dangling: unreachable objects are normal in a mirror and are
	// not corruption, so they are not reported.
	args := append([]string{}, gitSafetyArgs...)
	args = append(args, e.fsckRuleArgs(ctx)...)
	args = append(args, "-C", target, "fsck", "--no-dangling")

	fsck := exec.CommandContext(ctx, tools.Path("git"), args...)
	fsck.Env = e.isolatedGitEnv()
	fsck.WaitDelay = gitWaitDelay

	output, err := fsck.CombinedOutput()
	if err != nil {

		// Cancelling kills fsck mid-check, and a killed fsck looks like a
		// failed one. Without this test a healthy mirror interrupted by
		// Ctrl+C would be quarantined.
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

		// Any failure, even an unverifiable one, withdraws the earlier
		// "passed" record.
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

	if warnings := fsckWarnings(string(output)); len(warnings) > 0 {
		e.logger.Emit(
			logging.Events.Mirror.FsckWarnings,
			logging.WithRepo(repo),
			logging.WithDetails(map[string]any{
				"count": len(warnings),
				"first": warnings[0],
			}),
		)
	}

	e.fsck.passed(repo.Key(), e.now())

	e.logger.Emit(
		logging.Events.Mirror.FsckCompleted,
		logging.WithRepo(repo),
		logging.WithDuration(e.now().Sub(started)),
	)

	return nil
}
