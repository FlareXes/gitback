package domain

import (
	"strings"
	"time"
)

// A snapshot's file name is its FileStamp, then partialMarker if some mirrors
// were failing when it was made, then snapshotSuffix:
//
//	2026-01-02T03-04-05Z.tar.zst
//	2026-01-02T03-04-05Z.partial.tar.zst
//
// SnapshotName writes such a name and ParseSnapshotName reads it. No other
// code should spell one or take one apart.
const (
	snapshotSuffix = ".tar.zst"
	partialMarker  = ".partial"
)

// SnapshotName is the file name of a snapshot made at taken. Names of
// different times sort in time order.
func SnapshotName(taken time.Time, partial bool) string {
	if partial {
		return FileStamp(taken) + partialMarker + snapshotSuffix
	}
	return FileStamp(taken) + snapshotSuffix
}

// ParseSnapshotName is the inverse of SnapshotName. ok is false for every name
// that SnapshotName would not write, such as "photos.tar.zst" or a snapshot
// that was renamed.
func ParseSnapshotName(name string) (taken time.Time, partial, ok bool) {

	stamp := strings.TrimSuffix(name, snapshotSuffix)
	stamp, partial = strings.CutSuffix(stamp, partialMarker)

	taken, err := ParseFileStamp(stamp)

	// Writing the name again catches everything the lines above let through:
	// a missing suffix, or a fraction of a second, which time.Parse accepts.
	if err != nil || SnapshotName(taken, partial) != name {
		return time.Time{}, false, false
	}

	return taken, partial, true
}
