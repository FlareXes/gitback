package health

type HealthReport struct {
	GeneratedAt string `json:"generated_at"`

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

	Warnings        []string `json:"warnings,omitempty"`
	Recommendations []string `json:"recommendations,omitempty"`

	// uninspected is set when a part of the backup could not be looked at
	// (see couldNotInspect in health.go). Not part of the JSON: the warning says what.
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
	// genuinely failed. Deliberately excluded from Failed and from
	// updateStatus's warning trigger — nothing is actually wrong; the
	// next sync will simply retry them.
	Interrupted int `json:"interrupted,omitempty"`
}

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

type SnapshotHealth struct {
	Count  uint64 `json:"count"`
	Size   int64  `json:"size"`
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

type DiskHealth struct {
	Path        string `json:"path"`
	Free        uint64 `json:"free"`
	Total       uint64 `json:"total"`
	FreePercent uint8  `json:"free_percent"`
	Device      uint64 `json:"-"` // Don't include this field when marshaling to JSON

	// Low is set when FreePercent is below health.minimum_free_disk_percent.
	Low bool `json:"low,omitempty"`
}

type SyncHealth struct {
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

type RetentionHealth struct {
	Enabled bool `json:"enabled"`
	Keep    int  `json:"keep"`
}

// Count returns the total number of names in the list.
func (l OrphanList) Count() int {
	return len(l.Repositories) + len(l.Gists)
}
