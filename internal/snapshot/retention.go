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

func isPartial(name string) bool {
	return strings.HasSuffix(name, partialMarker+archiveSuffix)
}

// planRetention returns the snapshot file names to delete, given every
// snapshot name in the directory and how many complete snapshots to keep.
//
// Two rules, both about never losing a good backup to a bad one:
//
//  1. Only complete snapshots count toward keep. A run of partial snapshots
//     (some mirrors failing) must not push the last good ones out.
//  2. A partial snapshot is kept until a complete snapshot newer than it
//     exists; after that it is superseded and deleted. Partial snapshots
//     are never the reason a complete one is deleted.
//
// Names start with a UTC timestamp, so sorting them sorts them in time.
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

// ApplyRetention removes old snapshots after a
// successful snapshot creation (see planRetention for what is kept).
//
// Retention is disabled when configured <= 0.
func ApplyRetention(cfg *config.Config, logger *logging.Logger) error {

	snapshotDir := cfg.Snapshot.OutputDirectory
	snapshotRetentionCount := cfg.Snapshot.Retention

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

	// Nothing to delete is still an answer. Without this event a log shows
	// retention_started and then nothing, which reads like a cleanup that
	// hung or died.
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

		// delete snapshot file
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

		// delete corresponding checksum file
		checksum := snapshot + ".sha256"

		checksumPath := filepath.Join(
			snapshotDir,
			checksum,
		)

		// if checksum file doesn't exist, skip it and keep filename for logs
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
