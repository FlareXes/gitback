package domain

import (
	"testing"
	"time"
)

func TestSnapshotName(t *testing.T) {

	taken := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	for name, partial := range map[string]bool{
		"2026-01-02T03-04-05Z.tar.zst":         false,
		"2026-01-02T03-04-05Z.partial.tar.zst": true,
	} {
		if got := SnapshotName(taken, partial); got != name {
			t.Errorf("SnapshotName(partial = %v) = %q, want %q", partial, got, name)
		}

		gotTaken, gotPartial, ok := ParseSnapshotName(name)
		if !ok || gotPartial != partial || !gotTaken.Equal(taken) {
			t.Errorf("ParseSnapshotName(%q) = %v, %v, %v", name, gotTaken, gotPartial, ok)
		}
	}
}

func TestParseSnapshotName_refusesOtherNames(t *testing.T) {

	for _, name := range []string{
		"",
		".tar.zst",
		"photos.tar.zst",
		"photos.partial.tar.zst",
		"2026-01-02.tar.zst",
		"2026-13-02T03-04-05Z.tar.zst",   // no such month
		"2026-01-02T03-04-05.5Z.tar.zst", // a fraction of a second
		"2026-01-02T03-04-05Z-before-upgrade.tar.zst", // renamed
		"old-2026-01-02T03-04-05Z.tar.zst",
		"2026-01-02T03-04-05Z",
		"2026-01-02T03-04-05Z.partial",
		"2026-01-02T03-04-05Z.tar.zst.sha256",
		"2026-01-02T03-04-05Z.tar.zst.tmp",
	} {
		if taken, partial, ok := ParseSnapshotName(name); ok {
			t.Errorf("ParseSnapshotName(%q) = %v, %v, true; want it refused", name, taken, partial)
		}
	}
}
