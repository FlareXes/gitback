package store

import (
	"path/filepath"
	"testing"
	"time"
)

// A zero finish time means "no sync has completed yet". It must be left out
// of the file, not written as the year 1.
func TestSaveMirrors_zeroCompletedTimeIsLeftOut(t *testing.T) {

	path := filepath.Join(t.TempDir(), "mirrors.json")

	if err := SaveMirrors(path, time.Now(), time.Time{}, nil, nil); err != nil {
		t.Fatal(err)
	}

	state, err := LoadMirrors(path)
	if err != nil {
		t.Fatal(err)
	}

	if state.SyncCompletedAt != "" {
		t.Errorf("sync_completed_at = %q, want none", state.SyncCompletedAt)
	}
	if state.SyncStartedAt == "" {
		t.Error("sync_started_at is missing")
	}
}
