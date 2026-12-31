package logging

// This file is the single source of truth for every event gitback can
// log. Logger.Emit only accepts an EventDef — there is no way to log a
// bare string — so adding a new log line always means adding an entry
// here first.
//
// Rules for adding a new event:
//  1. Pick the right Component* constant (types.go). Add a new one
//     only if this event genuinely belongs to a subsystem that
//     doesn't have one yet.
//  2. Give it a Code unique within that Component, snake_case,
//     verb-led ("clone_failed", not "failed_clone").
//  3. Set Level to the severity this event ALWAYS has. If the same
//     condition is sometimes worse than other times, that's two
//     events, not one event logged at two levels.
//  4. Write Message as a fixed, complete description — no variables.
//     Good: "Failed to clone repository mirror". Bad: "clone failed".
//  5. Write Remediation for anything Warn or above: a concrete next
//     action. Leave it empty only for Info, or when the action really
//     is "nothing — this will be retried automatically" (say that).
//  6. Check whether an existing EventDef already fits before adding a
//     new one — don't create "clone_error" next to "clone_failed".

// The types below group the catalog by component, so a call site reads as
// logging.Events.Mirror.CloneFailed and the compiler finds a misspelt event.
// Each group's Component matches the Component* constant its events use.

// ConfigEvents covers credential/config resolution, not sync or
// snapshot behavior.
type ConfigEvents struct {
	TokenSourceResolved EventDef
}

// GitHubEvents are the events of talking to GitHub: discovery runs, the pages
// it fetches, and the state of the token and the API rate limit.
type GitHubEvents struct {
	DiscoveryStarted     EventDef
	DiscoveryCompleted   EventDef
	DiscoveryFailed      EventDef
	DiscoveryInterrupted EventDef

	DiscoverySummary EventDef
	PageFetched      EventDef

	RateLimit         EventDef
	TokenExpiringSoon EventDef
}

// InventoryEvents are about the inventory files, the lists of repositories and
// gists that discovery writes and sync reads.
type InventoryEvents struct {
	// Written: discovery saved the inventory of one kind.
	Written EventDef

	Missing    EventDef
	Empty      EventDef
	ReadFailed EventDef
}

// MirrorEvents are everything that happens to one mirror: clone, update,
// retry, the integrity check, quarantine and recovery. Most come in a
// started / completed / failed set, and the *Interrupted ones are what a
// cancelled run logs instead of a failure.
type MirrorEvents struct {
	CloneStarted   EventDef
	CloneCompleted EventDef
	CloneFailed    EventDef

	UpdateStarted   EventDef
	UpdateCompleted EventDef
	UpdateFailed    EventDef

	Retry EventDef

	FsckStarted   EventDef
	FsckCompleted EventDef
	FsckFailed    EventDef

	// FsckSkipped: the mirror passed a check recently enough that
	// sync.fsck_interval_days says to leave it alone this time.
	FsckSkipped EventDef

	// The record of past checks (fsck.json) could not be read or written.
	// Either way the effect is only that more mirrors get checked.
	FsckStateLoadFailed EventDef
	FsckStateSaveFailed EventDef
	// FsckUnverified: fsck could not give a verdict (git missing, killed,
	// permissions). The mirror is NOT judged corrupt and is left alone.
	FsckUnverified EventDef
	// FsckRulesUnavailable: git did not say which fsck rules it supports, so
	// badly written upstream objects count as corruption in this run.
	FsckRulesUnavailable EventDef
	// FsckWarnings: the mirror passed, but fsck had remarks, such as badly
	// written upstream objects. FsckCompleted follows it.
	FsckWarnings EventDef

	QuarantineStarted          EventDef
	QuarantineCompleted        EventDef
	QuarantineFailed           EventDef
	QuarantineCleanupCompleted EventDef
	QuarantineCleanupFailed    EventDef

	CorruptionDetected EventDef
	RecoverySucceeded  EventDef
	RecoveryFailed     EventDef

	StateSaveFailed EventDef

	CloneInterrupted    EventDef
	UpdateInterrupted   EventDef
	FsckInterrupted     EventDef
	RecoveryInterrupted EventDef
	RecoveryDeferred    EventDef
}

// SyncEvents are about a sync run as a whole, as opposed to one mirror in it.
type SyncEvents struct {
	Started   EventDef
	Completed EventDef
	Failed    EventDef
	Summary   EventDef

	// CompletedWithFailures: the sync ran to the end but some mirrors failed.
	CompletedWithFailures EventDef

	Interrupted EventDef
}

// SnapshotEvents follow a snapshot through its steps in order: the check of
// the mirrors, the archive, the integrity test and checksum, and retention.
type SnapshotEvents struct {
	Started   EventDef
	Completed EventDef
	// CompletedPartial: a snapshot was written while some mirrors were
	// failing (--force). It is named *.partial.tar.zst and never prunes.
	CompletedPartial EventDef
	Failed           EventDef
	Interrupted      EventDef

	VerificationStarted EventDef
	VerificationPassed  EventDef
	VerificationFailed  EventDef

	ArchiveStarted   EventDef
	ArchiveCompleted EventDef

	// ArchiveTested: the compressed archive was read back in full and
	// decoded cleanly (zstd -t). Until this passes it is not a backup.
	ArchiveTested EventDef

	ChecksumStarted   EventDef
	ChecksumCompleted EventDef

	Summary EventDef

	RetentionDisabled  EventDef
	RetentionStarted   EventDef
	RetentionCompleted EventDef
	RetentionFailed    EventDef

	CollisionDetected EventDef
}

// RunEvents describe one invocation of a command as a whole.
type RunEvents struct {
	// Started is the first entry of an invocation. It records which
	// command ran and which build ran it, which no other entry does.
	Started EventDef
}

// LockEvents are about the lock that keeps two commands from changing the
// same installation at once.
type LockEvents struct {
	Acquired EventDef
	Released EventDef
	Busy     EventDef
}

// HealthEvents record that a health report was made. The report itself is
// the entry's details.
type HealthEvents struct {
	HealthReport EventDef
}

// DoctorEvents record that doctor ran. The diagnosis is in the entry's
// details.
type DoctorEvents struct {
	ReportGenerated EventDef
}

// LogRetentionEvents are about pruning old log files, which the logger does
// when it opens (see pruneOldLogs).
type LogRetentionEvents struct {
	Pruned           EventDef
	PruneFailed      EventDef
	UnrecognizedFile EventDef
}

// FilesystemEvents are about the directories GitBack writes to: ones that went
// missing, a full disk, and a directory that another installation owns.
type FilesystemEvents struct {
	DirectoryRecreated EventDef
	DiskFull           EventDef
	OwnershipConflict  EventDef
	OwnershipFailed    EventDef
}

// EventCatalog holds every event, grouped by component. It is the only place
// events are declared.
type EventCatalog struct {
	Config       ConfigEvents
	GitHub       GitHubEvents
	Inventory    InventoryEvents
	Mirror       MirrorEvents
	Sync         SyncEvents
	Snapshot     SnapshotEvents
	Run          RunEvents
	Lock         LockEvents
	Health       HealthEvents
	Doctor       DoctorEvents
	LogRetention LogRetentionEvents
	Filesystem   FilesystemEvents
}

// Events is the catalog. Use it as logger.Emit(logging.Events.Mirror.CloneFailed, ...).
// The values are read-only by convention; nothing should assign to them.
var Events = EventCatalog{

	Config: ConfigEvents{
		TokenSourceResolved: EventDef{
			Component: ComponentConfig,
			Code:      "token_source_resolved",
			Level:     Info,
			Message:   "GitHub token resolved for use",
		},
	},

	GitHub: GitHubEvents{
		DiscoveryStarted: EventDef{
			Component: ComponentGitHub,
			Code:      "discovery_started",
			Level:     Info,
			Message:   "GitHub discovery started",
		},
		DiscoveryCompleted: EventDef{
			Component: ComponentGitHub,
			Code:      "discovery_completed",
			Level:     Info,
			Message:   "GitHub discovery completed for a resource type",
		},
		DiscoveryFailed: EventDef{
			Component:   ComponentGitHub,
			Code:        "discovery_failed",
			Level:       Error,
			Message:     "GitHub discovery failed",
			Remediation: "Run `gitback doctor` to check network connectivity and token validity, then retry.",
		},
		DiscoveryInterrupted: EventDef{
			Component:   ComponentGitHub,
			Code:        "discovery_interrupted",
			Level:       Warn,
			Message:     "GitHub discovery was interrupted before completion",
			Remediation: "Re-run `gitback discover` to finish refreshing the inventory.",
		},
		DiscoverySummary: EventDef{
			Component: ComponentGitHub,
			Code:      "discovery_summary",
			Level:     Info,
			Message:   "GitHub discovery run summary",
		},
		PageFetched: EventDef{
			Component: ComponentGitHub,
			Code:      "page_fetched",
			Level:     Info,
			Message:   "Fetched a page of results from the GitHub API",
		},
		RateLimit: EventDef{
			Component: ComponentGitHub,
			Code:      "rate_limit",
			Level:     Info,
			Message:   "GitHub API rate limit status",
		},
		TokenExpiringSoon: EventDef{
			Component:   ComponentGitHub,
			Code:        "token_expiring_soon",
			Level:       Warn,
			Message:     "GitHub token is approaching its expiration date",
			Remediation: "Generate a replacement token before it expires, then run `gitback init --force` (or `gitback init --use-env-token`).",
		},
	},

	Inventory: InventoryEvents{
		Written: EventDef{
			Component: ComponentInventory,
			Code:      "written",
			Level:     Info,
			Message:   "Inventory file written",
		},
		Missing: EventDef{
			Component:   ComponentInventory,
			Code:        "missing",
			Level:       Error,
			Message:     "Inventory file not found",
			Remediation: "Run `gitback discover` to generate it.",
		},
		Empty: EventDef{
			Component:   ComponentInventory,
			Code:        "empty",
			Level:       Warn,
			Message:     "Inventory file is empty",
			Remediation: "Run `gitback discover` to populate it.",
		},
		ReadFailed: EventDef{
			Component:   ComponentInventory,
			Code:        "read_failed",
			Level:       Error,
			Message:     "Inventory file could not be read",
			Remediation: "Check file permissions; if the file is corrupted, run `gitback discover` to regenerate it.",
		},
	},

	Mirror: MirrorEvents{
		CloneStarted: EventDef{
			Component: ComponentMirror,
			Code:      "clone_started",
			Level:     Info,
			Message:   "Mirror clone started",
		},
		CloneCompleted: EventDef{
			Component: ComponentMirror,
			Code:      "clone_completed",
			Level:     Info,
			Message:   "Mirror clone completed",
		},
		CloneFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "clone_failed",
			Level:       Error,
			Message:     "Mirror clone failed",
			Remediation: "Check network connectivity and GitHub token permissions; gitback retries automatically on the next sync.",
		},

		UpdateStarted: EventDef{
			Component: ComponentMirror,
			Code:      "update_started",
			Level:     Info,
			Message:   "Mirror update started",
		},
		UpdateCompleted: EventDef{
			Component: ComponentMirror,
			Code:      "update_completed",
			Level:     Info,
			Message:   "Mirror update completed",
		},
		UpdateFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "update_failed",
			Level:       Error,
			Message:     "Mirror update failed",
			Remediation: "Check network connectivity and GitHub token permissions; gitback retries automatically on the next sync.",
		},

		Retry: EventDef{
			Component:   ComponentMirror,
			Code:        "retry",
			Level:       Warn,
			Message:     "Retrying a failed git operation",
			Remediation: "No action needed yet; investigate if this repository keeps failing across multiple sync runs.",
		},

		FsckStarted: EventDef{
			Component: ComponentMirror,
			Code:      "fsck_started",
			Level:     Info,
			Message:   "Mirror integrity check started",
		},
		FsckCompleted: EventDef{
			Component: ComponentMirror,
			Code:      "fsck_completed",
			Level:     Info,
			Message:   "Mirror integrity check passed",
		},
		FsckSkipped: EventDef{
			Component: ComponentMirror,
			Code:      "fsck_skipped",
			Level:     Info,
			Message:   "Mirror integrity check skipped, passed recently",
		},
		FsckStateLoadFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_state_load_failed",
			Level:       Warn,
			Message:     "Record of past integrity checks could not be read",
			Remediation: "Every mirror will be checked this run. If the file keeps failing, delete fsck.json from the state directory; it is rebuilt automatically.",
		},
		FsckStateSaveFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_state_save_failed",
			Level:       Warn,
			Message:     "Record of past integrity checks could not be written",
			Remediation: "Mirrors will be checked again next run. Check free space and permissions in the state directory.",
		},
		FsckFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_failed",
			Level:       Error,
			Message:     "Mirror integrity check failed",
			Remediation: "The mirror will be quarantined and gitback will attempt automatic recovery via a fresh clone.",
		},

		FsckUnverified: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_unverified",
			Level:       Error,
			Message:     "Mirror integrity check could not run to a verdict",
			Remediation: "The mirror was left untouched, not quarantined. Fix the cause shown in the error (git not installed, a git ownership or permission problem, out of memory) and re-run `gitback sync`.",
		},

		FsckRulesUnavailable: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_rules_unavailable",
			Level:       Warn,
			Message:     "git did not list its integrity check rules",
			Remediation: "Mirrors are still checked, but one with badly written upstream history may be reported as corrupt. Check that `git help -c` works and lists settings starting with \"fsck.\".",
		},

		FsckWarnings: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_warnings",
			Level:       Warn,
			Message:     "Mirror integrity check passed with warnings",
			Remediation: "The mirror is kept and synced as usual. The usual cause is an old commit that upstream wrote badly, which GitBack stores as it is. Run `git fsck` in the mirror to see every warning.",
		},

		QuarantineStarted: EventDef{
			Component: ComponentMirror,
			Code:      "quarantine_started",
			Level:     Info,
			Message:   "Corrupt mirror quarantine started",
		},
		QuarantineCompleted: EventDef{
			Component: ComponentMirror,
			Code:      "quarantine_completed",
			Level:     Info,
			Message:   "Corrupt mirror quarantined",
		},
		QuarantineFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "quarantine_failed",
			Level:       Error,
			Message:     "Failed to quarantine a corrupt mirror",
			Remediation: "Check filesystem permissions on the quarantine directory; manual intervention may be required.",
		},
		QuarantineCleanupCompleted: EventDef{
			Component: ComponentMirror,
			Code:      "quarantine_cleanup_completed",
			Level:     Info,
			Message:   "Quarantined copies removed after successful recovery",
		},
		QuarantineCleanupFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "quarantine_cleanup_failed",
			Level:       Warn,
			Message:     "Failed to remove a quarantined mirror after recovery",
			Remediation: "Manually inspect and remove the stale entry under the quarantine directory.",
		},

		CorruptionDetected: EventDef{
			Component:   ComponentMirror,
			Code:        "corruption_detected",
			Level:       Critical,
			Message:     "Mirror corruption detected",
			Remediation: "gitback will quarantine the mirror and attempt automatic recovery via a fresh clone.",
		},
		RecoverySucceeded: EventDef{
			Component: ComponentMirror,
			Code:      "recovery_succeeded",
			Level:     Info,
			Message:   "Corrupt mirror recovered successfully",
		},
		RecoveryFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "recovery_failed",
			Level:       Critical,
			Message:     "Automatic recovery of a corrupt mirror failed",
			Remediation: "Manual intervention required: inspect the quarantined mirror and consider a manual re-clone.",
		},

		StateSaveFailed: EventDef{
			Component:   ComponentMirror,
			Code:        "state_save_failed",
			Level:       Error,
			Message:     "Failed to save mirror sync state",
			Remediation: "Check disk space and permissions on the state directory; this run's results may be missing from `gitback health`.",
		},

		CloneInterrupted: EventDef{
			Component:   ComponentMirror,
			Code:        "clone_interrupted",
			Level:       Warn,
			Message:     "Mirror clone was interrupted before completion",
			Remediation: "Re-run `gitback sync` to retry this repository.",
		},
		UpdateInterrupted: EventDef{
			Component:   ComponentMirror,
			Code:        "update_interrupted",
			Level:       Warn,
			Message:     "Mirror update was interrupted before completion",
			Remediation: "Re-run `gitback sync` to retry this repository.",
		},
		FsckInterrupted: EventDef{
			Component:   ComponentMirror,
			Code:        "fsck_interrupted",
			Level:       Warn,
			Message:     "Mirror integrity check was interrupted before completion",
			Remediation: "Re-run `gitback sync`; this mirror was not modified.",
		},
		RecoveryInterrupted: EventDef{
			Component:   ComponentMirror,
			Code:        "recovery_interrupted",
			Level:       Warn,
			Message:     "Automatic recovery was interrupted (e.g. ctrl+c) before completion",
			Remediation: "The mirror remains safely quarantined; re-run `gitback sync` to retry recovery.",
		},
		RecoveryDeferred: EventDef{
			Component:   ComponentMirror,
			Code:        "recovery_deferred",
			Level:       Warn,
			Message:     "Automatic recovery deferred due to interruption (e.g. ctrl+c)",
			Remediation: "Re-run `gitback sync`; the mirror will be re-cloned fresh.",
		},
	},

	Sync: SyncEvents{
		Started: EventDef{
			Component: ComponentSync,
			Code:      "started",
			Level:     Info,
			Message:   "Sync started",
		},
		Completed: EventDef{
			Component: ComponentSync,
			Code:      "completed",
			Level:     Info,
			Message:   "Sync completed",
		},
		Failed: EventDef{
			Component:   ComponentSync,
			Code:        "failed",
			Level:       Error,
			Message:     "Sync failed",
			Remediation: "Check the error details and run `gitback doctor` to diagnose the environment.",
		},
		Summary: EventDef{
			Component: ComponentSync,
			Code:      "summary",
			Level:     Info,
			Message:   "Sync run summary",
		},
		CompletedWithFailures: EventDef{
			Component:   ComponentSync,
			Code:        "completed_with_failures",
			Level:       Warn,
			Message:     "Sync finished but some mirrors failed",
			Remediation: "Run `gitback health` to see which mirrors failed and why. Failed mirrors keep their last good copy.",
		},

		Interrupted: EventDef{
			Component:   ComponentSync,
			Code:        "interrupted",
			Level:       Warn,
			Message:     "Sync was interrupted before completion",
			Remediation: "Rerun `gitback sync` to finish backing up any remaining repositories.",
		},
	},

	Snapshot: SnapshotEvents{
		Started: EventDef{
			Component: ComponentSnapshot,
			Code:      "started",
			Level:     Info,
			Message:   "Snapshot creation started",
		},
		Completed: EventDef{
			Component: ComponentSnapshot,
			Code:      "completed",
			Level:     Info,
			Message:   "Snapshot creation completed",
		},
		CompletedPartial: EventDef{
			Component:   ComponentSnapshot,
			Code:        "completed_partial",
			Level:       Warn,
			Message:     "Snapshot created, but some mirrors were failing",
			Remediation: "The snapshot is marked partial and did not prune older snapshots. Run `gitback sync`, then `gitback snapshot`, to make a complete one.",
		},
		Failed: EventDef{
			Component:   ComponentSnapshot,
			Code:        "failed",
			Level:       Error,
			Message:     "Snapshot creation failed",
			Remediation: "Ensure `tar` and `zstd` are installed and the snapshot output directory is writable, then retry.",
		},
		Interrupted: EventDef{
			Component:   ComponentSnapshot,
			Code:        "interrupted",
			Level:       Warn,
			Message:     "Snapshot creation was interrupted before completion",
			Remediation: "Re-run `gitback snapshot` to retry.",
		},

		VerificationStarted: EventDef{
			Component: ComponentSnapshot,
			Code:      "verification_started",
			Level:     Info,
			Message:   "Pre-snapshot mirror verification started",
		},
		VerificationPassed: EventDef{
			Component: ComponentSnapshot,
			Code:      "verification_passed",
			Level:     Info,
			Message:   "Pre-snapshot mirror verification passed",
		},
		VerificationFailed: EventDef{
			Component:   ComponentSnapshot,
			Code:        "verification_failed",
			Level:       Error,
			Message:     "Pre-snapshot mirror verification failed",
			Remediation: "Run `gitback sync` to fix failing mirrors, or re-run with `--force` to snapshot anyway.",
		},

		ArchiveStarted: EventDef{
			Component: ComponentSnapshot,
			Code:      "archive_started",
			Level:     Info,
			Message:   "Snapshot archive creation started",
		},
		ArchiveCompleted: EventDef{
			Component: ComponentSnapshot,
			Code:      "archive_completed",
			Level:     Info,
			Message:   "Snapshot archive creation completed",
		},

		ChecksumStarted: EventDef{
			Component: ComponentSnapshot,
			Code:      "checksum_started",
			Level:     Info,
			Message:   "Snapshot checksum generation started",
		},
		ArchiveTested: EventDef{
			Component: ComponentSnapshot,
			Code:      "archive_tested",
			Level:     Info,
			Message:   "Snapshot archive passed its integrity test",
		},

		ChecksumCompleted: EventDef{
			Component: ComponentSnapshot,
			Code:      "checksum_completed",
			Level:     Info,
			Message:   "Snapshot checksum generation completed",
		},

		Summary: EventDef{
			Component: ComponentSnapshot,
			Code:      "summary",
			Level:     Info,
			Message:   "Snapshot run summary",
		},

		RetentionDisabled: EventDef{
			Component: ComponentSnapshot,
			Code:      "retention_disabled",
			Level:     Info,
			Message:   "Snapshot retention is disabled",
		},
		RetentionStarted: EventDef{
			Component: ComponentSnapshot,
			Code:      "retention_started",
			Level:     Info,
			Message:   "Snapshot retention cleanup started",
		},
		RetentionCompleted: EventDef{
			Component: ComponentSnapshot,
			Code:      "retention_completed",
			Level:     Info,
			Message:   "Snapshot retention cleanup completed",
		},
		RetentionFailed: EventDef{
			Component:   ComponentSnapshot,
			Code:        "retention_failed",
			Level:       Error,
			Message:     "Failed to delete an old snapshot during retention cleanup",
			Remediation: "Check filesystem permissions on the snapshot output directory.",
		},

		CollisionDetected: EventDef{
			Component:   ComponentSnapshot,
			Code:        "collision_detected",
			Level:       Error,
			Message:     "Snapshot output path already exists",
			Remediation: "Remove or move aside the conflicting file, or retry after the current minute has passed.",
		},
	},

	Run: RunEvents{
		Started: EventDef{
			Component: ComponentRun,
			Code:      "started",
			Level:     Info,
			Message:   "Command started",
		},
	},

	Lock: LockEvents{
		Acquired: EventDef{
			Component: ComponentLock,
			Code:      "acquired",
			Level:     Info,
			Message:   "Process lock acquired",
		},
		Released: EventDef{
			Component: ComponentLock,
			Code:      "released",
			Level:     Info,
			Message:   "Process lock released",
		},
		Busy: EventDef{
			Component:   ComponentLock,
			Code:        "busy",
			Level:       Warn,
			Message:     "Could not acquire the gitback process lock",
			Remediation: "Another gitback process is already running; wait for it to finish, or check for a stuck process holding the lock file.",
		},
	},

	Health: HealthEvents{
		HealthReport: EventDef{
			Component: ComponentHealth,
			Code:      "report_generated",
			Level:     Info,
			Message:   "Health report generated",
		},
	},

	Doctor: DoctorEvents{
		ReportGenerated: EventDef{
			Component: ComponentDoctor,
			Code:      "report_generated",
			Level:     Info,
			Message:   "Doctor diagnostic report generated",
		},
	},

	LogRetention: LogRetentionEvents{
		Pruned: EventDef{
			Component: ComponentLogRetention,
			Code:      "pruned",
			Level:     Info,
			Message:   "Old log files pruned",
		},
		PruneFailed: EventDef{
			Component:   ComponentLogRetention,
			Code:        "prune_failed",
			Level:       Warn,
			Message:     "Failed to prune one or more old log files",
			Remediation: "Check filesystem permissions on the log directory.",
		},
		UnrecognizedFile: EventDef{
			Component:   ComponentLogRetention,
			Code:        "unrecognized_file",
			Level:       Warn,
			Message:     "Found a file matching gitback's log naming pattern with an unparseable date",
			Remediation: "Manually inspect the file; remove it if it is not a genuine gitback log file.",
		},
	},

	Filesystem: FilesystemEvents{
		DirectoryRecreated: EventDef{
			Component:   ComponentFilesystem,
			Code:        "directory_recreated",
			Level:       Warn,
			Message:     "A required directory was missing and has been recreated",
			Remediation: "No action needed; investigate why the directory was removed if this recurs.",
		},
		DiskFull: EventDef{
			Component:   ComponentFilesystem,
			Code:        "disk_full",
			Level:       Error,
			Message:     "No space left on device",
			Remediation: "Free space on the affected volume (see details.volumes_free_bytes), or point storage.mirror_root / snapshot.output_directory at a larger volume, then re-run. Previous state files were left untouched.",
		},
		OwnershipConflict: EventDef{
			Component:   ComponentFilesystem,
			Code:        "ownership_conflict",
			Level:       Error,
			Message:     "A storage directory belongs to another gitback instance",
			Remediation: "Point storage.mirror_root / snapshot.output_directory at a directory this instance owns, or delete the .gitback-owner marker (see details.marker) if the other instance is retired. Nothing was written.",
		},
		OwnershipFailed: EventDef{
			Component:   ComponentFilesystem,
			Code:        "ownership_claim_failed",
			Level:       Error,
			Message:     "Could not record ownership of a storage directory",
			Remediation: "Ensure storage.mirror_root and snapshot.output_directory exist and are writable by this user, then re-run.",
		},
	},
}
