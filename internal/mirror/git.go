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
	"github.com/flarexes/gitback/internal/tools"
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

// runGit runs git with args and returns its combined output. It is the one
// place GitBack runs git against GitHub, so retries, timeouts and error
// classification live here. gitSafetyArgs go before args, and env is the
// environment the process gets (see gitEnv). repo only labels log entries.
//
// Each attempt runs under its own timeout. If git fails, classifyGit
// decides from its output whether trying again can help; if so, runGit waits
// n times retryWait after attempt n and tries again, up to
// sync.retry_attempts. It returns at once, without retrying, for:
//
//   - a timeout (returned as ErrGitTimeout)
//   - a cancelled run
//   - a full disk (returned as the disk-full error)
//   - an error that classifyGit calls permanent, such as bad credentials
//
// A failure is returned as a *gitError carrying git's own message and the
// cause when it was established.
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
			tools.Path("git"),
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

		// Cancelled (Ctrl+C, SIGTERM): do not start another process just to
		// have it killed.
		if ctx.Err() != nil {
			return lastOutput, ctx.Err()
		}

		// A full disk will not clear by itself. Returning now, rather than
		// waiting out the backoff, lets the caller stop the whole run.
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

		// Linear backoff: n times retryWait (5s by default, then 10s). A
		// timer in a select, not time.Sleep, so Ctrl+C ends the wait at once
		// instead of after the full delay.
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
