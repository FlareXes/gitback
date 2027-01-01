package tools

import "os"

// inheritedVars are the only variables a program GitBack runs gets from
// GitBack's own environment: how to reach the network, and which certificates
// to trust. Corporate networks need them.
var inheritedVars = []string{
	"HTTPS_PROXY", "https_proxy",
	"ALL_PROXY", "all_proxy",
	"NO_PROXY", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR",
	"GIT_SSL_CAINFO", "GIT_SSL_CAPATH",
}

// Env is the environment for a program GitBack runs. It is an allow list, so
// a variable that changes what the program does cannot slip in because nobody
// thought of it (GIT_SSL_NO_VERIFY, for one, makes git accept any server).
func Env() []string {

	env := []string{
		"PATH=/usr/bin:/bin",

		// Not a directory, so no program finds settings there: git older than
		// 2.32 reads ~/.gitconfig whatever GIT_CONFIG_GLOBAL says, and curl
		// takes passwords from ~/.netrc.
		"HOME=/dev/null",

		// GitBack looks for git's English messages.
		"LC_ALL=C",
	}

	for _, name := range inheritedVars {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}

	return env
}
