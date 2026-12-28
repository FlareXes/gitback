package snapshot

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/logging"
)

// archiveSuffix ends every snapshot file name. Partial snapshots carry
// partialMarker just before it: "<stamp>.partial.tar.zst".
const (
	archiveSuffix = ".tar.zst"
	partialMarker = ".partial"

	// tempSuffix follows archiveSuffix while a snapshot is being written.
	// Retention and health match archiveSuffix at the end of a name, so
	// neither sees an unfinished snapshot.
	tempSuffix = ".tmp"
)

// archiveName is the file name of a snapshot made at stamp (a
// domain.FileStamp). A partial snapshot was made while some mirrors were
// failing, so it is named differently and retention treats it differently.
func archiveName(stamp string, partial bool) string {
	if partial {
		return stamp + partialMarker + archiveSuffix
	}
	return stamp + archiveSuffix
}

// isPartial reports whether a snapshot file name is a partial snapshot.
func isPartial(name string) bool {
	return strings.HasSuffix(name, partialMarker+archiveSuffix)
}

// planRetention returns the snapshot file names to delete, given every
// snapshot name in the directory and how many complete snapshots to keep.
//
// Two rules, so that a bad snapshot never costs a good one:
//
//  1. Only complete snapshots count toward keep, so a run of partial
//     snapshots cannot push the last good ones out.
//  2. A partial snapshot stays until a complete snapshot newer than it
//     exists. After that it is superseded and deleted.
//
// Names start with a fixed-width UTC timestamp, so comparing the names as
// strings compares them in time.
func planRetention(names []string, keep int) []string {

	var complete, partial []string
	for _, name := range names {
		if isPartial(name) {
			partial = append(partial, name)
		} else {
			complete = append(complete, name)
		}
	}

	sort.Strings(complete)
	sort.Strings(partial)

	var toDelete []string

	if len(complete) > keep {
		toDelete = append(toDelete, complete[:len(complete)-keep]...)
	}

	if len(complete) > 0 {
		newest := strings.TrimSuffix(complete[len(complete)-1], archiveSuffix)

		for _, name := range partial {
			stamp := strings.TrimSuffix(name, partialMarker+archiveSuffix)
			if stamp < newest {
				toDelete = append(toDelete, name)
			}
		}
	}

	return toDelete
}

// ApplyRetention deletes old snapshots so that only snapshot.keep_last
// complete ones remain. It lists the snapshot directory, asks planRetention
// which files go, and removes each archive together with its .sha256 file.
// Create calls it after a complete snapshot has been written and tested.
//
// It does nothing when keep_last is 0 or less, which is the "keep
// everything" setting. A snapshot that cannot be deleted is logged and
// skipped, and the rest are still processed; the error returned is for
// failing to read the directory at all.
func ApplyRetention(cfg *config.Config, logger *logging.Logger) error {

	snapshotDir := cfg.Snapshot.OutputDirectory
	snapshotRetentionCount := cfg.Snapshot.KeepLast

	if snapshotRetentionCount <= 0 {
		logger.Emit(logging.Events.Snapshot.RetentionDisabled)
		return nil
	}

	logger.Emit(logging.Events.Snapshot.RetentionStarted)

	entries, err := os.ReadDir(snapshotDir)

	if err != nil {
		return err
	}

	var snapshots []string

	for _, entry := range entries {

		if entry.IsDir() {
			continue
		}

		name := entry.Name()

		if !strings.HasSuffix(name, archiveSuffix) {
			continue
		}

		snapshots = append(snapshots, name)
	}

	toDelete := planRetention(snapshots, snapshotRetentionCount)

	// Log the empty result too, or the log shows retention_started and
	// nothing after it, which looks like a cleanup that hung.
	if len(toDelete) == 0 {
		logger.Emit(
			logging.Events.Snapshot.RetentionCompleted,
			logging.WithDetails(map[string]any{
				"retention":         snapshotRetentionCount,
				"snapshots_kept":    len(snapshots),
				"deleted_snapshots": []string{},
			}),
		)
		return nil
	}

	var deletedSnapshots []string
	var deletedChecksums []string
	var missingChecksums []string
	var failedDeletions []string

	for _, snapshot := range toDelete {

		snapshotPath := filepath.Join(
			snapshotDir,
			snapshot,
		)

		if err := os.Remove(snapshotPath); err != nil {

			failedDeletions = append(
				failedDeletions,
				snapshot,
			)

			logger.Emit(
				logging.Events.Snapshot.RetentionFailed,
				logging.WithError(err),
			)

			continue
		}

		deletedSnapshots = append(
			deletedSnapshots,
			snapshot,
		)

		// The archive is gone. If the delete above had failed we would have
		// skipped to the next one, leaving the checksum beside the archive
		// that is still there.
		checksum := snapshot + ".sha256"

		checksumPath := filepath.Join(
			snapshotDir,
			checksum,
		)

		// A missing checksum is not an error (it may have been removed by
		// hand); it is only recorded.
		if _, err := os.Stat(checksumPath); os.IsNotExist(err) {

			missingChecksums = append(
				missingChecksums,
				checksum,
			)

			continue
		}

		if err := os.Remove(checksumPath); err != nil {

			failedDeletions = append(
				failedDeletions,
				checksum,
			)

			logger.Emit(
				logging.Events.Snapshot.RetentionFailed,
				logging.WithError(err),
			)

			continue
		}

		deletedChecksums = append(
			deletedChecksums,
			checksum,
		)
	}

	logger.Emit(
		logging.Events.Snapshot.RetentionCompleted,
		logging.WithDetails(map[string]any{
			"retention":         snapshotRetentionCount,
			"deleted_snapshots": deletedSnapshots,
			"deleted_checksums": deletedChecksums,
			"missing_checksums": missingChecksums,
			"failed_deletions":  failedDeletions,
		}),
	)

	return nil
}
