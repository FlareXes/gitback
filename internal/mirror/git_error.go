package mirror

import (
	"errors"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
)

// gitError is a failed git command with what GitBack could tell about it.
// Its text is git's own message (the exec error alone is just "exit status
// 128"), and Cause is set only when the message makes the category certain.
type gitError struct {
	cause domain.Cause
	msg   string
	err   error
}

func (g *gitError) Error() string { return g.msg }
func (g *gitError) Unwrap() error { return g.err }

// causeOf returns the category of a failure from git, or "" when it was not
// classified.
func causeOf(err error) domain.Cause {
	var ge *gitError
	if errors.As(err, &ge) {
		return ge.cause
	}
	return ""
}

// maxGitMessage caps how much of git's output is kept in an error, so one
// noisy failure cannot bloat the log or mirrors.json.
const maxGitMessage = 2000

// truncateMessage cuts msg to maxGitMessage bytes.
func truncateMessage(msg string) string {
	if len(msg) <= maxGitMessage {
		return msg
	}
	return msg[:maxGitMessage] + "… (truncated)"
}

// gitRule maps phrases in git's output to a category. Phrases are matched
// case-insensitively. retry says whether trying the same command again could
// plausibly help.
type gitRule struct {
	cause   domain.Cause
	retry   bool
	phrases []string
}

// gitRules are checked in order and the first match wins, so a specific
// phrase must come before a general one. Output that matches nothing stays
// unclassified and is retried: a category is only given when the message
// makes it certain.
var gitRules = []gitRule{
	// Waiting will not fix these: the answer from GitHub will be the same.
	{domain.CauseAuthFailure, false, []string{
		"authentication failed", "invalid username or password",
		"could not read username", "could not read password",
		"returned error: 401", "bad credentials",
	}},
	{domain.CauseNotFound, false, []string{
		"repository not found", "returned error: 404",
	}},
	{domain.CausePermissionDenied, false, []string{
		"returned error: 403", "permission denied", "access denied",
	}},
	{domain.CauseNetworkError, false, []string{
		// A certificate problem is a misconfiguration, not a blip.
		"ssl certificate problem", "certificate verify failed",
	}},
	// Transient: a later attempt often works.
	{domain.CauseNetworkError, true, []string{
		"could not resolve host", "connection timed out", "operation timed out",
		"connection reset", "connection refused", "failed to connect",
		"network is unreachable", "early eof", "the remote end hung up",
		"rpc failed", "unexpected disconnect", "transfer closed",
		"returned error: 5", "tls ", "ssl_",
	}},
}

// classifyGit decides the category of a failed git command from its output,
// and whether retrying is worthwhile. A zero cause means "not classified".
// It is pure so every case can be tested.
func classifyGit(output string) (cause domain.Cause, retry bool) {
	text := strings.ToLower(output)

	for _, rule := range gitRules {
		for _, phrase := range rule.phrases {
			if strings.Contains(text, phrase) {
				return rule.cause, rule.retry
			}
		}
	}

	return "", true
}
