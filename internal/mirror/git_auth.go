package mirror

import (
	"os"
	"path/filepath"
	"strings"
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
	content := `#!/bin/sh

case "$1" in
*Username*)
	echo "oauth2"
	;;
*Password*)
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

	env := e.isolatedGitEnv()

	// The inherited environment may already hold these (the token can
	// arrive as GITBACK_TOKEN). Remove them so each appears exactly once,
	// with the value set below.
	env = filterEnv(env, "GITBACK_TOKEN", "GIT_ASKPASS", "GIT_TERMINAL_PROMPT")

	env = append(env, "GIT_ASKPASS="+askPass)
	env = append(env, "GITBACK_TOKEN="+e.token)
	env = append(env, "GIT_TERMINAL_PROMPT=0")

	return env
}

// inheritedGitVars are the environment variables that can change what git
// does or where it looks, and that GitBack therefore never passes on: they
// could redirect a clone, inject configuration, load a helper program, or
// point git at another repository. A name also matches the variables that
// continue it with an underscore, so GIT_CONFIG covers GIT_CONFIG_GLOBAL.
//
// Variables that only affect transport (HTTPS_PROXY, SSL_CERT_FILE,
// GIT_SSL_CAINFO, GIT_CURL_VERBOSE) are kept, because corporate networks
// need them.
var inheritedGitVars = []string{
	"GIT_CONFIG", // also GIT_CONFIG_GLOBAL, GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n, ...
	"GIT_DIR",
	"GIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE",
	"GIT_EXEC_PATH",
	"GIT_PROXY_COMMAND",
	"GIT_SSH",
	"GIT_ALLOW_PROTOCOL",
	"GIT_EXTERNAL_DIFF",
	"GIT_REPLACE_REF_BASE",
}

// isolatedGitEnv is the environment every git subprocess starts from.
//
// git must behave the same on every machine and not be steered by the
// person's own git setup. A global credential helper would be handed the
// token and could store it in plain text, and a global url.<base>.insteadOf
// rule could send a clone somewhere else. So git's global and system
// configuration are switched off and the variables in inheritedGitVars are
// dropped.
//
// The locale is fixed too: gitRules and environmentMarkers decide what a
// failure means from git's English text, which git translates when the
// person's locale asks for it.
func (e *Engine) isolatedGitEnv() []string {

	var env []string

	for _, kv := range os.Environ() {
		if !isInheritedGitVar(kv) {
			env = append(env, kv)
		}
	}

	env = filterEnv(env, "LC_ALL")

	return append(env,
		"LC_ALL=C", // overrides LANG, LANGUAGE and every other LC_*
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

// isInheritedGitVar reports whether the "KEY=value" entry is one GitBack
// refuses to inherit.
func isInheritedGitVar(kv string) bool {

	key, _, _ := strings.Cut(kv, "=")

	for _, name := range inheritedGitVars {
		if key == name || strings.HasPrefix(key, name+"_") {
			return true
		}
	}

	return false
}

// gitSafetyArgs go before the subcommand of every git call. An empty
// credential.helper value clears the list of helpers, including any set in
// the mirror's own config, which the environment settings above do not
// reach. None can receive the token.
var gitSafetyArgs = []string{"-c", "credential.helper="}

// filterEnv returns env without the entries for keys, comparing the part
// before "=" exactly, as os.Environ lays entries out. It filters in place
// and reuses env's storage, so the caller must use only the result.
func filterEnv(env []string, keys ...string) []string {

	filtered := env[:0]

	for _, kv := range env {

		skip := false

		for _, key := range keys {

			prefix := key + "="

			if len(kv) >= len(prefix) && kv[:len(prefix)] == prefix {
				skip = true
				break
			}
		}

		if !skip {
			filtered = append(filtered, kv)
		}
	}

	return filtered
}
