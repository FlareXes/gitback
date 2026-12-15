package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

func (c *Config) Validate() error {

	var issues []string

	mirrorIssue := directoryIssue("storage.mirror_root", c.Storage.MirrorRoot)
	snapshotIssue := directoryIssue("snapshot.output_directory", c.Snapshot.OutputDirectory)

	for _, issue := range []string{mirrorIssue, snapshotIssue} {
		if issue != "" {
			issues = append(issues, issue)
		}
	}

	// How the two directories relate is only meaningful once each is a
	// usable path on its own; otherwise one mistake reports twice.
	if mirrorIssue == "" && snapshotIssue == "" {
		if issue := relationIssue(c.Storage.MirrorRoot, c.Snapshot.OutputDirectory); issue != "" {
			issues = append(issues, issue)
		}
	}

	if c.Sync.Workers < 1 {
		issues = append(
			issues,
			"sync.workers must be >= 1",
		)
	}

	if c.Sync.RetryAttempts < 1 {
		issues = append(
			issues,
			"sync.retry_attempts must be >= 1",
		)
	}

	if c.Sync.GitTimeoutMinutes < 0 {
		issues = append(
			issues,
			"sync.git_timeout_minutes must be >= 0 (0 means no limit)",
		)
	}

	if c.Health.MinimumFreeDiskPercent > 100 {

		issues = append(
			issues,
			"health.minimum_free_disk_percent must be between 0 and 100",
		)
	}

	if c.Sync.FsckIntervalDays < 0 {
		issues = append(
			issues,
			"sync.fsck_interval_days must be >= 0 (0 means check on every sync)",
		)
	}

	issues = append(issues, c.affiliationIssues()...)

	if c.Snapshot.KeepLast < 0 {
		issues = append(issues, "snapshot.keep_last must be >= 0 (0 keeps every snapshot)")
	}

	if c.Logging.DeleteAfterDays < 0 {
		issues = append(issues, "logging.delete_after_days must be >= 0 (0 keeps every log file)")
	}

	if c.Logging.KeepNewestFiles < 0 {
		issues = append(issues, "logging.keep_newest_files must be >= 0 (0 means no minimum)")
	}

	if c.Health.MaxSyncAgeHours < 0 {
		issues = append(
			issues,
			"health.max_sync_age_hours must be >= 0 (0 turns the check off)",
		)
	}

	if c.Health.MaxSnapshotAgeHours < 0 {
		issues = append(
			issues,
			"health.max_snapshot_age_hours must be >= 0 (0 turns the check off)",
		)
	}

	if len(issues) == 0 {
		return nil
	}

	var msg strings.Builder

	msg.WriteString("configuration validation failed:\n")

	for _, issue := range issues {
		fmt.Fprintf(&msg, " - %s\n", issue)
	}

	return errors.New(msg.String())
}

// directoryIssue checks one configured directory on its own and returns a
// description of the problem, or "" when the path is acceptable.
//
// Paths must be absolute: GitBack usually runs from cron or systemd,
// where the working directory is unpredictable, so a relative path would
// silently point somewhere different on every run.
func directoryIssue(key, path string) string {

	switch {

	case path == "":
		return key + " is required"

	case !filepath.IsAbs(path):
		msg := fmt.Sprintf("%s must be an absolute path (got %q)", key, path)

		// "~" is shell syntax; nothing in GitBack expands it.
		if strings.HasPrefix(path, "~") {
			msg += "; ~ is not expanded, write the full path"
		}

		return msg

	case filepath.Clean(path) == string(filepath.Separator):
		return key + " must not be the filesystem root"
	}

	return ""
}

// relationIssue rejects a mirror root and snapshot directory that are the
// same directory or sit inside one another. Snapshot retention deletes
// files in its directory, and the mirror root holds live data, so the two
// must never overlap.
func relationIssue(mirrorRoot, snapshotDir string) string {

	mirrorRoot = filepath.Clean(mirrorRoot)
	snapshotDir = filepath.Clean(snapshotDir)

	switch {

	case mirrorRoot == snapshotDir:
		return fmt.Sprintf(
			"storage.mirror_root and snapshot.output_directory must be different directories (both are %q)",
			mirrorRoot,
		)

	case strictlyInside(mirrorRoot, snapshotDir):
		return fmt.Sprintf(
			"storage.mirror_root (%q) must not be inside snapshot.output_directory (%q)",
			mirrorRoot, snapshotDir,
		)

	case strictlyInside(snapshotDir, mirrorRoot):
		return fmt.Sprintf(
			"snapshot.output_directory (%q) must not be inside storage.mirror_root (%q)",
			snapshotDir, mirrorRoot,
		)
	}

	return ""
}

// strictlyInside reports whether child lies below parent. Equal paths do not:
// the caller has already refused those with a message of their own. Comparing
// path components rather than string prefixes keeps "/data/mirrors" and
// "/data/mirrors-snapshots" from being mistaken for parent and child.
func strictlyInside(child, parent string) bool {

	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}

	return rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// affiliationIssues checks github.affiliation. An empty list would make
// discovery list nothing, so it is refused rather than read as "default".
func (c *Config) affiliationIssues() []string {

	if len(c.GitHub.Affiliation) == 0 {
		return []string{
			"github.affiliation must list at least one of: " + strings.Join(ValidAffiliations, ", "),
		}
	}

	var issues []string
	seen := map[string]bool{}

	for _, a := range c.GitHub.Affiliation {
		switch {
		case !slices.Contains(ValidAffiliations, a):
			issues = append(issues, fmt.Sprintf(
				"github.affiliation has unknown value %q (valid: %s)",
				a, strings.Join(ValidAffiliations, ", "),
			))
		case seen[a]:
			issues = append(issues, fmt.Sprintf("github.affiliation lists %q twice", a))
		}
		seen[a] = true
	}

	return issues
}
