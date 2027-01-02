package health

// HealthReport is everything `gitback health` knows about an installation at
// one moment. It is plain data, and it is also the --json output, so the json
// tags are part of the command's public interface: renaming a field breaks
// scripts that read it.
//
// Generate fills it section by section. A section that could not be gathered
// stays at its zero value and a warning says why, so a zero here can mean
// "none" or "could not look"; the warnings tell the two apart.
type HealthReport struct {
	// GeneratedAt is when the report was made, in the wall-clock format used
	// across GitBack's state files.
	GeneratedAt string `json:"generated_at"`

	// Status is the overall verdict: "healthy", "warning" or "critical",
	// in increasing severity. See updateStatus for what sets each.
	Status string `json:"status"`

	Repositories KindHealth `json:"repositories"`
	Gists        KindHealth `json:"gists"`

	Quarantine QuarantineHealth `json:"quarantine"`

	// Orphaned lists mirrors on disk that discovery no longer lists.
	// Informational only: it never affects Status, because nothing is
	// broken. See mirror.FindOrphans.
	Orphaned OrphanHealth `json:"orphaned"`

	Sync      SyncHealth      `json:"sync"`
	Snapshots SnapshotHealth  `json:"snapshots"`
	Disks     []DiskHealth    `json:"disks"`
	Retention RetentionHealth `json:"retention"`

	// Warnings say what is wrong and Recommendations say what to do about it.
	// They are separate lists, and not paired by position: one fix can answer
	// several warnings, and some advice has no warning behind it.
	Warnings        []string `json:"warnings,omitempty"`
	Recommendations []string `json:"recommendations,omitempty"`

	// uninspected is set when a part of the backup could not be looked at
	// (see couldNotInspect in health.go). updateStatus uses it to rule out
	// "healthy". It is not part of the JSON, because the warning already says
	// what could not be checked.
	uninspected bool
}

// KindHealth summarises the last sync of one kind of mirror (all repositories,
// or all gists).
type KindHealth struct {
	Total   int `json:"total"`
	Healthy int `json:"healthy"`
	Failed  int `json:"failed"`

	// Interrupted counts mirrors whose last sync attempt was cancelled
	// (domain.Outcome.Cause == domain.CauseCancelled) rather than
	// genuinely failed. It is counted apart from Failed and never turns the
	// status to a warning: nothing is wrong, and the next sync retries them.
	// Total = Healthy + Failed + Interrupted.
	Interrupted int `json:"interrupted,omitempty"`
}

// QuarantineHealth counts the mirrors sitting in the quarantine directory
// after a sync, which is where a corrupt mirror is moved while GitBack tries
// to clone it again. Any left there after a sync means recovery did not
// work, and the status becomes a warning.
type QuarantineHealth struct {
	Repositories int `json:"repositories"`
	Gists        int `json:"gists"`
}

// OrphanList is a set of mirror names, split by kind.
type OrphanList struct {
	Repositories []string `json:"repositories,omitempty"`
	Gists        []string `json:"gists,omitempty"`
}

// OrphanHealth separates intact-but-no-longer-updated mirrors from
// quarantined ones, because the appropriate action differs.
type OrphanHealth struct {
	// Mirrors are intact backups that `gitback sync` no longer updates.
	Mirrors OrphanList `json:"mirrors"`

	// Quarantine holds corrupt mirrors whose upstream is also gone, so
	// automatic recovery can never happen.
	Quarantine OrphanList `json:"quarantine"`
}

// SnapshotHealth describes the snapshots in the snapshot directory. Other
// archives in it are not counted.
// Count, Size and Latest include partial snapshots; the freshness fields
// below look at complete ones only.
type SnapshotHealth struct {
	// Count is how many snapshot archives there are, and Size their combined
	// size in bytes.
	Count uint64 `json:"count"`
	Size  int64  `json:"size"`

	// Latest is the newest snapshot's file name, partial or not.
	Latest string `json:"latest,omitempty"`

	// LatestComplete is the newest snapshot that is not partial. Freshness
	// is judged on this one: a partial snapshot is missing mirrors, so it
	// does not make the backup current.
	LatestComplete string `json:"latest_complete,omitempty"`

	// Stale is set when LatestComplete is older than
	// health.max_snapshot_age_hours,
	// or when snapshots exist but none is complete.
	Stale bool `json:"stale,omitempty"`

	// LimitHours is health.max_snapshot_age_hours when the check is on.
	LimitHours int `json:"limit_hours,omitempty"`

	// AgeSeconds is how long ago LatestComplete was taken, from the stamp in
	// its name. Unset when there is none or the name has no stamp.
	AgeSeconds *int64 `json:"age_seconds,omitempty"`
}

// DiskHealth is the free space on one filesystem that GitBack writes to.
type DiskHealth struct {
	Path string `json:"path"`

	// Free is the space a normal user can still use, in bytes, which is less
	// than the filesystem's raw free space when it keeps a reserve for root.
	// FreePercent is Free of Total rounded down, so 9.9% reads as 9 and trips
	// a limit of 10.
	Free        uint64 `json:"free"`
	Total       uint64 `json:"total"`
	FreePercent int    `json:"free_percent"`

	// Device identifies the filesystem so populateDisk can report each one
	// once. It means nothing to a reader, so it stays out of the JSON.
	Device uint64 `json:"-"`

	// Low is set when FreePercent is below health.minimum_free_disk_percent.
	Low bool `json:"low,omitempty"`
}

// SyncHealth is when the last sync ran, as recorded in the mirror state file.
type SyncHealth struct {
	// StartedAt and CompletedAt are the times the state file recorded, kept
	// as the text it holds. They are empty when no sync has been recorded.
	StartedAt   string `json:"started_at,omitempty"`
	CompletedAt string `json:"completed_at,omitempty"`

	// Stale is set when the last sync finished longer ago than
	// health.max_sync_age_hours.
	Stale bool `json:"stale,omitempty"`

	// LimitHours is health.max_sync_age_hours when the check is on.
	LimitHours int `json:"limit_hours,omitempty"`

	// AgeSeconds is how long ago the last sync finished. Unset when no sync
	// is recorded.
	AgeSeconds *int64 `json:"age_seconds,omitempty"`
}

// RetentionHealth restates the snapshot.keep_last setting: Enabled is whether
// old snapshots are pruned at all, and Keep how many are kept. It is
// informational and never changes the status.
type RetentionHealth struct {
	Enabled bool `json:"enabled"`
	Keep    int  `json:"keep"`
}

// Count returns the total number of names in the list.
func (l OrphanList) Count() int {
	return len(l.Repositories) + len(l.Gists)
}
