package mirror

import (
	"os"
	"path/filepath"

	"github.com/flarexes/gitback/internal/tools"
)

// askPassPattern names the helper scripts createAskPassScript writes, so the
// sweep below finds exactly those.
const askPassPattern = "gitback-askpass-*"

// chmodScript makes the helper script executable. A variable so a test can
// make it fail.
var chmodScript = os.Chmod

// createAskPassScript writes the helper git runs to get the credentials: it
// answers the username prompt with a fixed name and the password prompt with
// the token, which it reads from git's environment (see gitEnv), so the token
// never appears in the script, in a URL, or in a command line.
//
// The caller removes the file when git is done. If this fails part-way it
// removes the file itself and returns no name, so nothing is left behind.
func (e *Engine) createAskPassScript() (string, error) {

	// git runs this script whenever it needs a credential, passing the
	// prompt as $1. The username is a placeholder: GitHub accepts any
	// non-empty name when the password is a token.
	//
	// The token is for GitHub only. git also asks here for the password of a
	// proxy whose address has a user name and no password. Any other prompt
	// gets an empty answer.
	content := `#!/bin/sh

case "$1" in
*Username*)
	echo "oauth2"
	;;
"Password for 'https://oauth2@github.com': " | "Password for 'https://oauth2@gist.github.com': ")
	echo "$GITBACK_TOKEN"
	;;
esac
`

	file, err := os.CreateTemp(
		e.paths.TempDir,
		askPassPattern,
	)
	if err != nil {
		return "", err
	}

	name := file.Name()

	if _, err := file.WriteString(content); err != nil {
		file.Close()
		os.Remove(name)
		return "", err
	}

	// Close can be where a buffered write fails (a full disk), so its error
	// is checked.
	if err := file.Close(); err != nil {
		os.Remove(name)
		return "", err
	}

	// CreateTemp makes the file 0600; git needs to execute it.
	if err := chmodScript(name, 0700); err != nil {
		os.Remove(name)
		return "", err
	}

	return name, nil
}

// removeStaleAskPassScripts deletes helper scripts that earlier runs left
// behind. A run removes its own as it goes, so any that exist now belong to
// a run that was killed (a second Ctrl+C, SIGKILL, a crash). The run lock
// guarantees no live run is using them. They hold no secret, so this is
// tidiness and its failures are ignored.
func (e *Engine) removeStaleAskPassScripts() {

	stale, err := filepath.Glob(filepath.Join(e.paths.TempDir, askPassPattern))
	if err != nil {
		return
	}

	for _, name := range stale {
		os.Remove(name)
	}
}

// gitEnv builds the environment for a git subprocess that talks to GitHub:
// the isolated base environment (see isolatedGitEnv), plus the GitBack-managed
// token, handed over through GIT_ASKPASS, and no interactive prompts.
func (e *Engine) gitEnv(askPass string) []string {

	return append(e.isolatedGitEnv(),
		"GIT_ASKPASS="+askPass,
		"GITBACK_TOKEN="+e.token,
		"GIT_TERMINAL_PROMPT=0",
	)
}

// isolatedGitEnv is the environment every git subprocess starts from.
//
// git must behave the same on every machine and not be steered by the
// person's own git setup. A global credential helper would be handed the
// token and could store it in plain text, and a global url.<base>.insteadOf
// rule could send a clone somewhere else. So git's global and system
// configuration are switched off, and nothing is inherited but what tools.Env
// allows.
func (e *Engine) isolatedGitEnv() []string {

	return append(tools.Env(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", // for git older than 2.32, which ignores GIT_CONFIG_SYSTEM
		// Limits git, and anything it spawns, to the transports GitBack uses.
		"GIT_ALLOW_PROTOCOL="+e.protocols,

		// Stop a connection that has gone quiet long before the overall
		// timeout: below 1 KB/s for 2 minutes counts as stalled.
		"GIT_HTTP_LOW_SPEED_LIMIT=1000",
		"GIT_HTTP_LOW_SPEED_TIME=120",
	)
}

// gitSafetyArgs go before the subcommand of every git call. An empty
// credential.helper value clears the list of helpers, including any set in
// the mirror's own config, which the environment settings above do not
// reach. None can receive the token. Hooks are scripts git runs from the
// mirror's own directory; GitBack uses none.
var gitSafetyArgs = []string{"-c", "credential.helper=", "-c", "core.hooksPath=/dev/null"}
