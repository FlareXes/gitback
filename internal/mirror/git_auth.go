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

	// Close can report a write that only failed now (a full disk), so its
	// error counts.
	if err := file.Close(); err != nil {
		os.Remove(name)
		return "", err
	}

	if err := chmodScript(name, 0700); err != nil {
		os.Remove(name)
		return "", err
	}

	return name, nil
}

// removeStaleAskPassScripts deletes helper scripts that earlier runs left
// behind. A run removes its own scripts as it goes, so any that exist now
// belong to a run that was killed: a second Ctrl+C, SIGKILL, a crash. The
// run lock means no other GitBack run is using them. They hold no secret, so
// this is tidiness, not security. Failures are ignored for the same reason.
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
	env = filterEnv(env, "GITBACK_TOKEN", "GIT_ASKPASS", "GIT_TERMINAL_PROMPT")

	env = append(env, "GIT_ASKPASS="+askPass)
	env = append(env, "GITBACK_TOKEN="+e.token)
	env = append(env, "GIT_TERMINAL_PROMPT=0")

	return env
}

// inheritedGitVars are the environment variables that can change what git
// does or where it looks, and that GitBack therefore never inherits: they
// could redirect a clone, inject configuration, load a helper program, or
// point git at another repository. Names ending in "_" match as prefixes.
//
// Variables that only affect transport (HTTPS_PROXY, SSL_CERT_FILE,
// GIT_SSL_CAINFO, GIT_CURL_VERBOSE) are kept, because corporate networks
// need them.
var inheritedGitVars = []string{
	"GIT_CONFIG", // GIT_CONFIG, GIT_CONFIG_GLOBAL, GIT_CONFIG_COUNT, GIT_CONFIG_KEY_n, ...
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
// GitBack's git calls must behave the same on every machine and must not be
// steered by the person's own git setup. Without this, a global credential
// helper would be handed the GitHub token and could write it to disk in plain
// text, and a global url.<base>.insteadOf rule could quietly send a clone
// somewhere else. So git's global and system configuration are switched off
// and the variables in inheritedGitVars are dropped.
func (e *Engine) isolatedGitEnv() []string {

	var env []string

	for _, kv := range os.Environ() {
		if !isInheritedGitVar(kv) {
			env = append(env, kv)
		}
	}

	return append(env,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", // for git older than 2.32, which ignores GIT_CONFIG_SYSTEM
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
// credential.helper clears any helper list, so even a helper configured in
// the mirror's own config cannot receive the token.
var gitSafetyArgs = []string{"-c", "credential.helper="}

// filterEnv returns env with any entries for the given keys removed.
// Keys are compared exactly as they appear before "=", matching how
// os.Environ() formats entries.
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
