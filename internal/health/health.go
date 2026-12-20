package health

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/mirror"
	"github.com/flarexes/gitback/internal/store"
)

// Generate builds the health report as of the current time.
//
// It reads the mirror state file, the quarantine and mirror directories, the
// snapshot directory and the disks, and changes none of them. It never fails
// because one thing could not be read: that part is left empty and a warning
// is added, so the caller always gets a report. The error return is for
// failures that stop a report altogether, and nothing produces one today.
func Generate(cfg *config.Config, paths store.Paths) (*HealthReport, error) {
	return generate(cfg, paths, time.Now())
}

// generate is Generate with the clock passed in, so tests can say what time
// it is instead of racing the real one.
//
// It runs in three passes, and the order matters:
//  1. populate*: each gathers one section of facts from disk (and may add
//     warnings for what it could not read).
//  2. populateWarnings and populateRecommendations: turn the facts into
//     text, and need all of them to be in place.
//  3. updateStatus: reads the finished report and sets the overall status.
//
// Status starts at "healthy" so a report with nothing wrong needs no code.
func generate(cfg *config.Config, paths store.Paths, now time.Time) (*HealthReport, error) {

	report := &HealthReport{
		GeneratedAt: domain.Wall(now),

		// updateStatus sets the real value at the end; this is only the
		// starting point.
		Status: "healthy",

		Retention: RetentionHealth{
			Enabled: cfg.Snapshot.KeepLast > 0,
			Keep:    cfg.Snapshot.KeepLast,
		},
	}

	// The populate* functions do not depend on each other and none returns
	// an error: on failure each adds a warning and leaves its section empty.
	// That keeps the report complete when one section cannot be gathered.
	// populateFreshness is last because it needs the sync time and the
	// snapshot list the earlier ones read.
	populateSyncStatus(cfg, paths, report)
	populateQuarantine(cfg, report)
	populateOrphans(cfg, paths, report)
	populateSnapshots(cfg, report)
	populateDisk(cfg, report)
	populateFreshness(cfg, report, now)

	populateWarnings(cfg, report)
	populateRecommendations(cfg, paths, report)
	updateStatus(cfg, report)

	return report, nil
}

// couldNotInspect records a warning for something health was unable to look
// at, such as an unreadable directory. A part of the backup nobody could
// check is not a healthy one, so it also marks the report as uninspected,
// which keeps updateStatus from returning "healthy". That matters for the
// exit status: a scheduler would otherwise get 0 exactly when health could
// not see.
func couldNotInspect(report *HealthReport, format string, args ...any) {
	report.Warnings = append(report.Warnings, fmt.Sprintf(format, args...))
	report.uninspected = true
}

// populateSyncStatus reads the mirror state file and fills in when the last
// sync ran and how many repositories and gists are healthy, failed or
// interrupted. Gists are counted only when gist backup is enabled in the
// config, so a setup without gists shows no Gists section.
//
// There are two ways to end up with no counts, and they are told apart:
// a missing file is the normal state before the first sync and only warns,
// while a file that exists but cannot be read or parsed is reported as
// could-not-inspect, since it points at corruption. A readable file that
// lists no mirrors also warns, because nothing has been backed up.
func populateSyncStatus(cfg *config.Config, paths store.Paths, report *HealthReport) {

	data, err := store.LoadMirrors(paths.MirrorsStateFile)
	if err != nil {

		if errors.Is(err, os.ErrNotExist) {
			// Expected on a fresh install, and also what a machine looks
			// like where sync has never completed. updateStatus treats
			// "no mirrors recorded" as a warning either way.
			report.Warnings = append(report.Warnings, "mirror state unavailable")
			report.Recommendations = append(report.Recommendations, syncFirstAdvice)
		} else {
			// File exists but couldn't be read/parsed — likely
			// corruption, distinct from "hasn't synced yet".
			couldNotInspect(report, "mirror state file is unreadable: %v", err)
			report.Recommendations = append(
				report.Recommendations,
				fmt.Sprintf("inspect %s; it may be corrupted", paths.MirrorsStateFile),
			)
		}

		return
	}

	report.Sync.StartedAt = data.SyncStartedAt
	report.Sync.CompletedAt = data.SyncCompletedAt

	for _, repo := range data.Repositories {
		report.Repositories.Total++
		switch {
		case repo.LastSuccess:
			report.Repositories.Healthy++
		case repo.Cause == domain.CauseCancelled:
			report.Repositories.Interrupted++
		default:
			report.Repositories.Failed++
		}
	}

	// Counted only with gist backup on; with it off report.Gists stays
	// zero and the CLI leaves the section out.
	if cfg.GitHub.BackupGists {
		for _, gist := range data.Gists {
			report.Gists.Total++
			switch {
			case gist.LastSuccess:
				report.Gists.Healthy++
			case gist.Cause == domain.CauseCancelled:
				report.Gists.Interrupted++
			default:
				report.Gists.Failed++
			}
		}
	}

	// A state file that records no mirrors is a backup that has not happened,
	// not a healthy one, even though it has zero failures.
	if hasNoMirrors(report) {
		report.Warnings = append(report.Warnings, "mirror state records no mirrors: nothing has been backed up")
		report.Recommendations = append(report.Recommendations, syncFirstAdvice)
	}
}

// syncFirstAdvice is the next step when there is nothing backed up yet.
const syncFirstAdvice = "run `gitback discover`, then `gitback sync`"

// hasNoMirrors reports whether the last sync recorded no mirrors at all.
// It is also true when the mirror state could not be loaded, since then
// nothing is known to be backed up either.
func hasNoMirrors(report *HealthReport) bool {
	return report.Repositories.Total+report.Gists.Total == 0
}

// populateQuarantine counts the mirrors still in quarantine, which are the
// ones automatic recovery did not fix. The mirror package does the counting
// because it owns the quarantine layout (including the suffix added when the
// same mirror is quarantined more than once), so the two cannot disagree.
// If repositories or gists cannot be read, the other kind is still counted and
// a could-not-inspect warning is added.
func populateQuarantine(cfg *config.Config, report *HealthReport) {

	repositories, gists, err := mirror.CountQuarantined(cfg)
	if err != nil {
		couldNotInspect(report, "could not inspect quarantine: %v", err)
	}

	report.Quarantine.Repositories = repositories
	report.Quarantine.Gists = gists
}

// populateOrphans records mirrors that exist on disk but are no longer in
// the inventory, as found by mirror.FindOrphans, split into live mirrors
// (intact, just not updated any more) and quarantined ones (corrupt, and
// with no upstream left to recover from). An orphan is not a fault, so it
// adds no warning of its own and never changes the status; only a failure to
// do the check does, and what was found is still kept.
func populateOrphans(cfg *config.Config, paths store.Paths, report *HealthReport) {

	orphans, err := mirror.FindOrphans(cfg, paths)
	if err != nil {
		couldNotInspect(report, "could not check for orphaned mirrors: %v", err)
	}

	report.Orphaned.Mirrors = OrphanList{
		Repositories: orphans.Repositories,
		Gists:        orphans.Gists,
	}
	report.Orphaned.Quarantine = OrphanList{
		Repositories: orphans.QuarantinedRepositories,
		Gists:        orphans.QuarantinedGists,
	}
}

// populateSnapshots scans the snapshot directory and records how many
// snapshot archives there are, their total size, the newest one, and the
// newest complete one.
//
// Only *.tar.zst files count, so other files a person keeps in that
// directory are ignored; checksum files, for one, are not snapshots. The
// newest is found by sorting the names, which works because a snapshot's name
// starts with its UTC time stamp. A missing or unreadable directory is a
// could-not-inspect warning, not an error.
func populateSnapshots(cfg *config.Config, report *HealthReport) {

	entries, err := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if err != nil {
		couldNotInspect(report, "could not read snapshot directory: %v", err)
		return
	}

	var snapshots, completeSnapshots []string
	var totalSize int64

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()

		// Skips the .sha256 files and anything else in the directory.
		if !strings.HasSuffix(name, ".tar.zst") {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			// The file may have been deleted since ReadDir listed it, for
			// example by retention pruning. One missing file does not
			// spoil the count.
			continue
		}

		report.Snapshots.Count++
		totalSize += info.Size()
		snapshots = append(snapshots, name)

		// "<stamp>.partial.tar.zst" is a snapshot made while some mirrors
		// were failing. It is counted, but it never makes the backup current,
		// so it stays out of completeSnapshots.
		if !strings.HasSuffix(name, ".partial.tar.zst") {
			completeSnapshots = append(completeSnapshots, name)
		}
	}

	if len(snapshots) == 0 {
		return
	}

	report.Snapshots.Size = totalSize

	// A name starts with its fixed-width UTC stamp, so sorting the names
	// sorts them by time.
	sort.Strings(snapshots)
	report.Snapshots.Latest = snapshots[len(snapshots)-1]

	if len(completeSnapshots) > 0 {
		sort.Strings(completeSnapshots)
		report.Snapshots.LatestComplete = completeSnapshots[len(completeSnapshots)-1]
	}
}

// populateFreshness notices a backup that has stopped happening. Every other
// check looks at what the last run did, and none of them can see a scheduler
// that stopped calling gitback, because then nothing runs and nothing fails.
// Comparing the last sync and the newest complete snapshot with the clock is
// the only way to see that.
//
// It works in two steps: populateAges records the ages, then the two check
// functions compare each with its limit and add a warning and a
// recommendation when it is over. The ages are recorded whatever the limits
// are, so a person can read them even with a check turned off.
// health.max_sync_age_hours and health.max_snapshot_age_hours are separate
// because the two often run on different schedules; 0 turns a check off.
func populateFreshness(cfg *config.Config, report *HealthReport, now time.Time) {
	populateAges(report, now)
	checkSyncFreshness(cfg, report)
	checkSnapshotFreshness(cfg, report)
}

// populateAges records how long ago the last sync finished and the newest
// complete snapshot was taken. An age stays unset when there is nothing to
// measure or the time cannot be read.
//
// Snapshots are judged by the UTC stamp in the file name rather than the
// file's modification time, because copying or restoring a file changes its
// mtime and not its name.
func populateAges(report *HealthReport, now time.Time) {

	if report.Sync.CompletedAt != "" {
		if finished, err := time.Parse(time.RFC3339, report.Sync.CompletedAt); err == nil {
			report.Sync.AgeSeconds = ageSeconds(now.Sub(finished))
		}
	}

	if report.Snapshots.LatestComplete != "" {
		stamp := strings.TrimSuffix(report.Snapshots.LatestComplete, ".tar.zst")

		// A *.tar.zst somebody else put there has no stamp. Not ours to judge.
		if taken, err := domain.ParseFileStamp(stamp); err == nil {
			report.Snapshots.AgeSeconds = ageSeconds(now.Sub(taken))
		}
	}
}

// ageSeconds returns d as whole seconds, as a pointer because nil means
// "age unknown" in the report. A negative d, a recorded time in the future,
// is returned as it is; the readers treat it as zero.
func ageSeconds(d time.Duration) *int64 {
	seconds := int64(d / time.Second)
	return &seconds
}

// checkSyncFreshness compares the age of the last sync with
// health.max_sync_age_hours. Over the limit, it marks the sync stale and adds
// a warning and a recommendation that points at the scheduler as well as at
// running sync by hand. It records the limit in the report even when
// nothing is stale, so the renderer can show it.
//
// It returns without a verdict in two cases: the check is off (limit 0), or
// no time is recorded, which the "no mirrors" warning already covers. A
// recorded time that cannot be parsed is a could-not-inspect warning.
func checkSyncFreshness(cfg *config.Config, report *HealthReport) {

	if cfg.Health.MaxSyncAgeHours <= 0 {
		return
	}

	limit := time.Duration(cfg.Health.MaxSyncAgeHours) * time.Hour
	report.Sync.LimitHours = cfg.Health.MaxSyncAgeHours

	// With no recorded time there is nothing to age; the "no mirrors" check
	// already reports that case.
	if report.Sync.CompletedAt == "" {
		return
	}

	if report.Sync.AgeSeconds == nil {
		couldNotInspect(report, "could not read the time of the last sync: %q", report.Sync.CompletedAt)
		return
	}

	age := time.Duration(*report.Sync.AgeSeconds) * time.Second

	if age > limit {
		report.Sync.Stale = true
		report.Warnings = append(
			report.Warnings,
			fmt.Sprintf("last sync finished %s ago (limit %s)", formatAge(age), formatAge(limit)),
		)
		report.Recommendations = append(
			report.Recommendations,
			"run `gitback sync`, and check that whatever schedules gitback is still running",
		)
	}
}

// checkSnapshotFreshness does for the newest complete snapshot what
// checkSyncFreshness does for the sync, with these differences:
//   - no snapshots at all is left alone, since the "consider creating a
//     snapshot" recommendation covers it.
//   - snapshots that are all partial are stale outright, because none of them
//     can restore everything.
//   - a complete snapshot whose name has no readable stamp gets no verdict,
//     as there is no time to compare.
func checkSnapshotFreshness(cfg *config.Config, report *HealthReport) {

	if cfg.Health.MaxSnapshotAgeHours <= 0 {
		return
	}

	limit := time.Duration(cfg.Health.MaxSnapshotAgeHours) * time.Hour
	report.Snapshots.LimitHours = cfg.Health.MaxSnapshotAgeHours

	// None at all is covered by "consider creating a snapshot".
	if report.Snapshots.Count == 0 {
		return
	}

	if report.Snapshots.LatestComplete == "" {
		report.Snapshots.Stale = true
		report.Warnings = append(report.Warnings, "no complete snapshot exists, only partial ones")
		report.Recommendations = append(
			report.Recommendations,
			"fix the failing mirrors and run `gitback snapshot`",
		)
		return
	}

	if report.Snapshots.AgeSeconds == nil {
		return
	}

	age := time.Duration(*report.Snapshots.AgeSeconds) * time.Second

	if age > limit {
		report.Snapshots.Stale = true
		report.Warnings = append(
			report.Warnings,
			fmt.Sprintf("newest complete snapshot is %s old (limit %s)", formatAge(age), formatAge(limit)),
		)
		report.Recommendations = append(
			report.Recommendations,
			"run `gitback snapshot`, or `gitback run` to sync and snapshot together",
		)
	}
}

// formatAge writes a duration for a warning: "30h" up to two days, then whole
// days ("5 days"). It is used for both the age and the limit in a warning, so
// the two are always in the same unit.
func formatAge(d time.Duration) string {

	hours := int(d.Hours())

	if hours < 48 {
		return fmt.Sprintf("%dh", hours)
	}

	return fmt.Sprintf("%d days", hours/24)
}

// populateDisk records the free and total space of the filesystems that hold
// the mirror root and the snapshot directory. When both are on one
// filesystem it is listed once, because they share the same free space and
// two rows would suggest two budgets. A path that cannot be measured is a
// could-not-inspect warning and the other path is still reported.
func populateDisk(cfg *config.Config, report *HealthReport) {

	volumes := []string{
		cfg.Storage.MirrorRoot,
	}

	// An empty snapshot directory is skipped, not measured.
	if cfg.Snapshot.OutputDirectory != "" {
		volumes = append(volumes, cfg.Snapshot.OutputDirectory)
	}

	// Remembers the filesystems already listed (see DiskHealth.Device).
	seen := make(map[uint64]struct{})

	for _, path := range volumes {

		disk, err := diskUsage(path)
		if err != nil {
			// The other path may still be measurable.
			couldNotInspect(report, "could not read disk usage for %s: %v", path, err)
			continue
		}

		// Skip if we've already reported this device
		if _, ok := seen[disk.Device]; ok {
			continue
		}
		seen[disk.Device] = struct{}{}

		report.Disks = append(report.Disks, *disk)
	}
}

// populateWarnings turns the counts the populate* functions gathered into
// warnings: failed mirrors, quarantined mirrors, and disks under
// health.minimum_free_disk_percent. The last of those also sets Low on the
// disk. It does not cover staleness or things that could not be inspected,
// because the functions that found those already wrote their warnings. These
// three are written here because they are judged against the config after
// all the facts are in.
func populateWarnings(cfg *config.Config, report *HealthReport) {

	// Failed mirrors (repositories + gists)
	failedMirrors := report.Repositories.Failed + report.Gists.Failed
	if failedMirrors > 0 {
		report.Warnings = append(
			report.Warnings,
			fmt.Sprintf(
				"%s unhealthy",
				domain.Count(failedMirrors, "mirror", "mirrors"),
			),
		)
	}

	// Quarantine (repositories + gists)
	quarantined := report.Quarantine.Repositories + report.Quarantine.Gists
	if quarantined > 0 {

		report.Warnings = append(
			report.Warnings,
			fmt.Sprintf(
				"%s quarantined",
				domain.Count(quarantined, "mirror", "mirrors"),
			),
		)
	}

	// Disk space
	for i := range report.Disks {
		disk := &report.Disks[i]
		if disk.FreePercent < cfg.Health.MinimumFreeDiskPercent {
			disk.Low = true
			report.Warnings = append(
				report.Warnings,
				fmt.Sprintf(
					"disk space below configured threshold on %s",
					disk.Path,
				),
			)
		}
	}
}

// populateRecommendations adds a next step for each problem the facts show:
// failed, interrupted and quarantined mirrors, orphans, low disks, no
// snapshots, and gist mirrors left behind with gist backup off. Each names
// the command to run or the path to inspect, and the wording follows the
// count ("it" or "them"). It is a separate pass from populateWarnings so
// warnings describe and recommendations prescribe, and so a fact can have
// advice without a warning (orphans and leftover gists change no status).
func populateRecommendations(cfg *config.Config, paths store.Paths, report *HealthReport) {

	// Failed mirrors
	if report.Repositories.Failed > 0 || report.Gists.Failed > 0 {
		report.Recommendations = append(
			report.Recommendations,
			fmt.Sprintf(
				"run `gitback sync` and inspect %s",
				paths.MirrorsStateFile,
			),
		)
	}

	// Interrupted mirrors
	interrupted := report.Repositories.Interrupted + report.Gists.Interrupted
	if interrupted > 0 {
		report.Recommendations = append(
			report.Recommendations,
			fmt.Sprintf(
				"%s %s not finished when the last run was interrupted; run `gitback sync` to finish %s",
				domain.Count(interrupted, "mirror", "mirrors"),
				domain.Form(interrupted, "was", "were"),
				domain.Form(interrupted, "it", "them"),
			),
		)
	}

	// Quarantine
	if report.Quarantine.Repositories > 0 || report.Quarantine.Gists > 0 {

		report.Recommendations = append(
			report.Recommendations,
			fmt.Sprintf(
				"run `gitback sync` for automatic recovery; if mirrors remain quarantined afterwards, inspect them manually at %s",
				cfg.Mirrors().QuarantineDir(),
			),
		)
	}

	// Orphaned live mirrors: intact, but frozen because discovery no
	// longer lists them.
	if n := report.Orphaned.Mirrors.Count(); n > 0 {
		report.Recommendations = append(
			report.Recommendations,
			fmt.Sprintf(
				"%s %s no longer in the inventory and will not be updated (deleted upstream, renamed, or access lost); keep %s as a backup, or remove %s from %s if unneeded",
				domain.Count(n, "mirror", "mirrors"),
				domain.Form(n, "is", "are"),
				domain.Form(n, "it", "them"),
				domain.Form(n, "it", "them"),
				cfg.Storage.MirrorRoot,
			),
		)
	}

	// Orphaned quarantined mirrors: corrupt AND upstream gone, so they
	// can never be recovered automatically.
	if n := report.Orphaned.Quarantine.Count(); n > 0 {
		report.Recommendations = append(
			report.Recommendations,
			fmt.Sprintf(
				"%s %s no longer in the inventory and cannot be recovered automatically; inspect %s in %s and remove %s if unneeded",
				domain.Count(n, "quarantined mirror", "quarantined mirrors"),
				domain.Form(n, "is", "are"),
				domain.Form(n, "it", "them"),
				cfg.Mirrors().QuarantineDir(),
				domain.Form(n, "it", "them"),
			),
		)
	}

	// Disk space
	for _, disk := range report.Disks {
		if disk.FreePercent < cfg.Health.MinimumFreeDiskPercent {
			report.Recommendations = append(
				report.Recommendations,
				fmt.Sprintf(
					"consider increasing available storage on %s",
					disk.Path,
				),
			)
		}
	}

	// With nothing synced there is nothing to snapshot, and the advice to
	// run the first sync already covers it.
	if report.Snapshots.Count == 0 && !hasNoMirrors(report) {
		report.Recommendations = append(
			report.Recommendations,
			"consider creating a snapshot",
		)
	}

	// Gist mirrors left on disk after gist backup was turned off. Sync no
	// longer touches them, so the advice says that and leaves the removal to
	// the person. A failure to count is ignored: this is only advice.
	if !cfg.GitHub.BackupGists {
		if count, err := mirror.CountLiveGistMirrors(cfg); err == nil && count > 0 {
			report.Recommendations = append(
				report.Recommendations,
				fmt.Sprintf(
					"gist backup is disabled, but %s %s at %s; gitback will not update or remove %s.",
					domain.Count(count, "existing gist mirror", "existing gist mirrors"),
					domain.Form(count, "remains", "remain"),
					cfg.Mirrors().KindDir(domain.KindGist),
					domain.Form(count, "it", "them"),
				),
			)
		}
	}
}

// updateStatus sets report.Status from the finished report. It is the single
// place where facts become a verdict:
//   - warning: nothing recorded, a stale sync or snapshot, anything that
//     could not be inspected, any failed mirror, or anything in quarantine.
//   - critical: any disk under health.minimum_free_disk_percent.
//   - healthy: none of the above.
//
// Disk space is the most severe because it threatens the next sync and
// snapshot instead of describing a past one. Interrupted mirrors, orphans
// and the retention setting do not change the status.
func updateStatus(cfg *config.Config, report *HealthReport) {

	report.Status = "healthy"

	if hasNoMirrors(report) || report.Sync.Stale || report.Snapshots.Stale || report.uninspected {
		report.Status = "warning"
	}

	if report.Repositories.Failed > 0 || report.Gists.Failed > 0 {
		report.Status = "warning"
	}

	if report.Quarantine.Repositories > 0 || report.Quarantine.Gists > 0 {
		report.Status = "warning"
	}

	for _, disk := range report.Disks {
		if disk.FreePercent < cfg.Health.MinimumFreeDiskPercent {
			report.Status = "critical"
			break
		}
	}
}

// diskUsage measures the filesystem that holds path with statfs and returns
// its free and total bytes, the free percentage (rounded down), and an ID for
// the filesystem. It calls statfs directly, which ties this package to Linux;
// doctor and the rest of GitBack are Linux-only for now as well. A filesystem
// that reports zero capacity is an error, since a percentage of nothing would
// divide by zero.
func diskUsage(path string) (*DiskHealth, error) {

	path = filepath.Clean(path)

	var stat syscall.Statfs_t

	if err := syscall.Statfs(path, &stat); err != nil {
		return nil, err
	}

	total := stat.Blocks * uint64(stat.Bsize)

	if total == 0 {
		return nil, fmt.Errorf(
			"filesystem %q reports zero capacity",
			path,
		)
	}

	free := stat.Bavail * uint64(stat.Bsize)

	return &DiskHealth{
		Path:        path,
		Free:        free,
		Total:       total,
		FreePercent: uint8((free * 100) / total),
		// The first word of the filesystem ID. Two paths on the same
		// filesystem share it, which is all populateDisk needs.
		Device: uint64(stat.Fsid.X__val[0]),
	}, nil
}
