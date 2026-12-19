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

// Generate builds the health report as of now.
func Generate(cfg *config.Config, paths store.Paths) (*HealthReport, error) {
	return generate(cfg, paths, time.Now())
}

// generate is Generate with the clock passed in, so tests can say what time
// it is instead of racing the real one.
func generate(cfg *config.Config, paths store.Paths, now time.Time) (*HealthReport, error) {

	report := &HealthReport{
		GeneratedAt: domain.Wall(now),

		// Optimistic default. updateStatus function downgrades this based on
		// what the populate* functions below find.
		Status: "healthy",

		Retention: RetentionHealth{
			Enabled: cfg.Snapshot.KeepLast > 0,
			Keep:    cfg.Snapshot.KeepLast,
		},
	}

	// Each populate* function is independent and self-contained: it
	// only ever appends to warnings/recommendations on failure, never
	// returns an error. This keeps the report complete even when one
	// section can't be gathered.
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
// at. A part of the backup nobody could check is not a healthy one, so this
// also keeps the status from being "healthy" (see updateStatus). Without
// that, the exit status stayed 0 exactly when health was blind, which is when
// a scheduler most needs to hear about it.
func couldNotInspect(report *HealthReport, format string, args ...any) {
	report.Warnings = append(report.Warnings, fmt.Sprintf(format, args...))
	report.uninspected = true
}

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

	// Gists are optional per config, so only count them if the user
	// has gist backup enabled — otherwise report.Gists stays zeroed
	// and the CLI renderer skips the section entirely.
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

	// A state file that records no mirrors is not a healthy backup, it is
	// a backup that has not happened. Without this, zero failures out of
	// zero mirrors reads as "healthy".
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

// populateQuarantine counts mirrors that remain quarantined after
// automatic recovery attempts. Counting is delegated to the mirror
// package, which owns the quarantine paths (including the timestamp
// suffix on repeated quarantines), so the two can't disagree.
func populateQuarantine(cfg *config.Config, report *HealthReport) {

	repositories, gists, err := mirror.CountQuarantined(cfg)
	if err != nil {
		couldNotInspect(report, "could not inspect quarantine: %v", err)
	}

	report.Quarantine.Repositories = repositories
	report.Quarantine.Gists = gists
}

// populateOrphans records mirrors that exist on disk but are no longer
// in the inventory. A failure to check is surfaced as a warning
// without hiding whatever was found.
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

// populateSnapshots scans the snapshot output directory and records the
// count, total size, and most recent snapshot by filename (snapshot
// filenames are expected to sort lexicographically by creation time).
func populateSnapshots(cfg *config.Config, report *HealthReport) {

	entries, err := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if err != nil {
		// Directory missing/unreadable is surfaced as a warning, not
		// a fatal error — the rest of the report is still useful.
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

		// Only count GitBack's own snapshot archives; ignore any
		// other files a user might have placed in this directory.
		if !strings.HasSuffix(name, ".tar.zst") {
			continue
		}

		info, err := entry.Info()
		if err != nil {
			// Skip entries we can't stat (e.g. removed mid-scan)
			// rather than failing the whole scan over one file.
			continue
		}

		report.Snapshots.Count++
		totalSize += info.Size()
		snapshots = append(snapshots, name)

		// "<stamp>.partial.tar.zst" is a snapshot made while some mirrors
		// were failing. It is kept, but it never makes the backup current.
		if !strings.HasSuffix(name, ".partial.tar.zst") {
			completeSnapshots = append(completeSnapshots, name)
		}
	}

	if len(snapshots) == 0 {
		return
	}

	report.Snapshots.Size = totalSize

	// Snapshot filenames are timestamp-prefixed, so a lexicographic
	// sort is equivalent to a chronological sort.
	sort.Strings(snapshots)
	report.Snapshots.Latest = snapshots[len(snapshots)-1]

	if len(completeSnapshots) > 0 {
		sort.Strings(completeSnapshots)
		report.Snapshots.LatestComplete = completeSnapshots[len(completeSnapshots)-1]
	}
}

// populateFreshness notices a backup that has stopped happening. Every
// other check looks at what the last run did; none of them can see that a
// scheduler stopped calling gitback weeks ago, because nothing runs and so
// nothing fails. Comparing the last sync and the newest complete snapshot
// with the clock is the only way to see it.
//
// The ages go into the report whatever the limits are, so a person can see
// them even with a check turned off. health.max_sync_age_hours and
// health.max_snapshot_age_hours are separate because the two often run on
// different schedules; 0 turns a check off.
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

func ageSeconds(d time.Duration) *int64 {
	seconds := int64(d / time.Second)
	return &seconds
}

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

// formatAge writes a duration the way a person would say it: hours up to
// two days, whole days after that.
func formatAge(d time.Duration) string {

	hours := int(d.Hours())

	if hours < 48 {
		return fmt.Sprintf("%dh", hours)
	}

	return fmt.Sprintf("%d days", hours/24)
}

// populateDisk reports free/total space for every distinct filesystem
// backing the mirror root and (if set) the snapshot output directory.
// Paths sharing a device are only reported once, since they share the
// same free-space figure.
func populateDisk(cfg *config.Config, report *HealthReport) {

	// More locations can be added here in the future without changing
	// the rest of the implementation.
	volumes := []string{
		cfg.Storage.MirrorRoot,
	}

	// Snapshots are optional.
	if cfg.Snapshot.OutputDirectory != "" {
		volumes = append(volumes, cfg.Snapshot.OutputDirectory)
	}

	// Multiple configured paths may live on the same filesystem.
	// Track device IDs so we only report each filesystem once.
	seen := make(map[uint64]struct{})

	for _, path := range volumes {

		disk, err := diskUsage(path)
		if err != nil {
			// A single unreadable path shouldn't prevent reporting
			// disk usage for the others.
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

// populateWarnings appends human-readable warnings derived from counts
// already gathered by the populate* functions above. This is where
// thresholds (disk space) are evaluated against config.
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

// populateRecommendations appends actionable next steps corresponding to
// the warnings above. Kept as a separate pass (rather than merged into
// populateWarnings) so warnings stay purely descriptive and
// recommendations stay purely prescriptive.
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

	// A snapshot of nothing is not worth recommending: the advice about
	// getting a first sync done already covers it.
	if report.Snapshots.Count == 0 && !hasNoMirrors(report) {
		report.Recommendations = append(
			report.Recommendations,
			"consider creating a snapshot",
		)
	}

	// Dangling gist mirrors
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

// updateStatus derives the overall report.Status from everything gathered
// above. Severity only ever escalates (healthy -> warning -> critical) —
// disk space below threshold is treated as the most severe condition
// since it risks future sync/snapshot failures, not just past ones.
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

// diskUsage reports free/total space for the filesystem backing path,
// using statfs directly rather than a third-party dependency since only
// Linux is supported for now.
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
		// Fsid identifies the filesystem itself, used by populateDisk
		// to de-duplicate paths that share a device.
		Device: uint64(stat.Fsid.X__val[0]),
	}, nil
}
