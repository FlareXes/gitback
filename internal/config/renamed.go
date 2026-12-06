package config

import (
	"fmt"
	"strings"
)

// TODO: remove this file in future.

// renamedSettings lists settings that an earlier GitBack accepted under a
// different name. The loader is strict, so an old name would be rejected as
// unknown; saying what replaced it is kinder than "not recognised".
//
// There is no automatic translation. A renamed setting is a different
// contract (max_age_hours became two settings), and a config file that
// quietly means something else than it says is the failure the strict
// loader exists to prevent. Remove an entry once the release that renamed
// it is old enough that nobody is upgrading from before it.
var renamedSettings = []struct {
	Old string
	New string
}{
	{"snapshot.retention", "snapshot.keep_last"},
	{"health.max_age_hours", "health.max_sync_age_hours and health.max_snapshot_age_hours"},
	{"logging.retention_days", "logging.delete_after_days"},
	{"logging.min_keep", "logging.keep_newest_files"},
}

// renamedSettingsError returns an error naming every renamed setting the
// file still uses, or nil. isSet reports whether the file sets a key.
func renamedSettingsError(file string, isSet func(key string) bool) error {

	var found []string

	for _, r := range renamedSettings {
		if isSet(r.Old) {
			found = append(found, fmt.Sprintf("  %s  ->  %s", r.Old, r.New))
		}
	}

	if len(found) == 0 {
		return nil
	}

	return fmt.Errorf(
		"%s uses settings that were renamed; edit the file:\n%s\n"+
			"(`gitback config example` shows every current setting)",
		file, strings.Join(found, "\n"),
	)
}
