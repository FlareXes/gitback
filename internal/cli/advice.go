package cli

import "github.com/flarexes/gitback/internal/domain"

// advice is what to tell a person about a failure category: what went wrong
// in plain words, and what to do about it. Only the causes a person can act
// on are listed; any other failure shows its raw error and no fix.
type advice struct {
	what string
	fix  string
}

// causeAdvice is the table of advice by cause. The rail shows the entry
// beside a failed mirror.
var causeAdvice = map[domain.Cause]advice{
	domain.CauseAuthFailure: {
		"GitHub rejected the token",
		"check the token has read access, or run `gitback init --force` with a new one",
	},
	domain.CauseNetworkError: {
		"could not reach GitHub",
		"check the network; the next run tries again",
	},
	domain.CausePermissionDenied: {
		"access to the repository was denied",
		"check the token can read it; `gitback discover` refreshes what is listed",
	},
	domain.CauseNotFound: {
		"the repository is not on GitHub any more",
		"run `gitback discover` to refresh the inventory",
	},
	domain.CauseTimeout: {
		"git ran out of time",
		"raise sync.git_timeout_minutes, or set it to 0 for no limit",
	},
	domain.CauseDiskFull: {
		"the disk is full",
		"free some space; the run stopped so the rest would not fail too",
	},
	domain.CauseCorruption: {
		"the mirror is damaged and could not be recovered",
		"it was set aside in quarantine; the next sync tries a fresh clone",
	},
}

// adviceFor returns the advice for cause. For a cause with no entry it
// returns the zero advice, whose fields are empty, so callers can print only
// what is present.
func adviceFor(cause domain.Cause) advice {
	return causeAdvice[cause]
}
