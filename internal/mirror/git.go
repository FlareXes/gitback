package mirror

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// ErrGitTimeout means a git command ran longer than sync.git_timeout_minutes
// and was killed. It deliberately does not wrap context.DeadlineExceeded:
// that would make a hung repository look like a cancelled run ("interrupted")
// instead of the failure it is.
var ErrGitTimeout = errors.New("git timed out")

// gitWaitDelay bounds how long we wait, after killing git, for its helper
// processes (git-remote-https) to release the output pipe. Without it a
// helper that outlives git would keep CombinedOutput blocked forever.
const gitWaitDelay = 10 * time.Second

// gitTimeout is the longest one git command may run; zero means no limit.
func (e *Engine) gitTimeout() time.Duration {
	if e.timeout > 0 {
		return e.timeout
	}
	return time.Duration(e.cfg.Sync.GitTimeoutMinutes) * time.Minute
}

// withGitTimeout derives the context for one git command: it ends after
// gitTimeout, or only when the run is cancelled if there is no limit.
func (e *Engine) withGitTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if limit := e.gitTimeout(); limit > 0 {
		return context.WithTimeout(ctx, limit)
	}
	return context.WithCancel(ctx)
}

// Execute a git command with retry support.
func (e *Engine) runGit(ctx context.Context, repo domain.Repo, env []string, args ...string) ([]byte, error) {

	var lastErr error
	var lastOutput []byte

	retryAttempts := e.cfg.Sync.RetryAttempts

	for attempt := 1; attempt <= retryAttempts; attempt++ {

		// Each attempt gets its own deadline (when a limit is set), so a hang
		// in one attempt cannot use up the time of the next.
		attemptCtx, cancel := e.withGitTimeout(ctx)

		cmd := exec.CommandContext(
			attemptCtx,
			"git",
			append(append([]string{}, gitSafetyArgs...), args...)...,
		)
		cmd.Env = env
		cmd.WaitDelay = gitWaitDelay

		output, err := cmd.CombinedOutput()

		// Only this attempt's deadline fired (the run itself is still going):
		// report a timeout, not a cancellation.
		timedOut := attemptCtx.Err() != nil && ctx.Err() == nil
		cancel()

		if timedOut {
			// A command that hung for the whole limit would hang again;
			// retrying would only multiply the wait.
			return output, &gitError{
				cause: domain.CauseTimeout,
				msg:   fmt.Sprintf("%s after %s", ErrGitTimeout, e.gitTimeout()),
				err:   ErrGitTimeout,
			}
		}

		if err == nil {
			return output, nil
		}

		cause, retry := classifyGit(string(output))

		lastErr = &gitError{
			cause: cause,
			msg:   truncateMessage(gitErrorMessage(output, err)),
			err:   err,
		}
		lastOutput = output

		// If the context is already canceled (e.g. Ctrl+C/SIGTERM via
		// runCancelable), stop retrying immediately rather than
		// attempting another doomed subprocess spawn.
		if ctx.Err() != nil {
			return lastOutput, ctx.Err()
		}

		// A full disk is not transient: retrying only burns 15s of
		// backoff per repo and hits the same wall. Fail fast and let
		// the caller stop the run.
		if derr := store.ExecDiskFull(err, output, e.cfg.Storage.MirrorRoot); store.IsDiskFull(derr) {
			return lastOutput, derr
		}

		// Bad credentials, a missing repository or a certificate problem
		// will answer the same way next time; do not wait to find out.
		if !retry || attempt == retryAttempts {
			break
		}

		e.logger.Emit(
			logging.Events.Mirror.Retry,
			logging.WithRepo(repo),
			logging.WithDetails(map[string]any{
				"attempt":      attempt,
				"max_attempts": retryAttempts,
				"error":        lastErr.Error(),
			}),
		)

		// Linear backoff: attempt 1 -> 5s, attempt 2 -> 10s.
		//
		// time.Sleep is not context-aware — it always runs for its
		// full duration regardless of cancellation. Using a select on
		// ctx.Done() alongside a timer means a signal arriving mid-wait
		// interrupts the backoff immediately instead of forcing the
		// shutdown to wait out up to 10s of a pointless sleep.
		wait := time.Duration(attempt) * e.retryWait
		timer := time.NewTimer(wait)

		select {
		case <-ctx.Done():
			timer.Stop()
			return lastOutput, ctx.Err()
		case <-timer.C:
		}
	}

	return lastOutput, lastErr
}
