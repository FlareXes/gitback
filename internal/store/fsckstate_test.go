package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFsckState_roundTrip(t *testing.T) {

	path := filepath.Join(t.TempDir(), "fsck.json")
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	if err := SaveFsckState(path, at, map[string]time.Time{"owner/a": at}); err != nil {
		t.Fatal(err)
	}

	got, err := LoadFsckState(path)
	if err != nil {
		t.Fatal(err)
	}
	if !got["owner/a"].Equal(at) || len(got) != 1 {
		t.Errorf("loaded %v", got)
	}
}

func TestLoadFsckState_missingFileIsNotExist(t *testing.T) {

	_, err := LoadFsckState(filepath.Join(t.TempDir(), "absent.json"))

	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("error = %v, want one satisfying os.ErrNotExist", err)
	}
}

// One bad entry must not lose the others: it is only checked again.
func TestLoadFsckState_skipsATimeItCannotRead(t *testing.T) {

	path := filepath.Join(t.TempDir(), "fsck.json")
	text := `{"generated_at":"x","verified":{"owner/good":"2026-10-01T12:00:00Z","owner/bad":"yesterday"}}`
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := LoadFsckState(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got["owner/good"]; !ok || len(got) != 1 {
		t.Errorf("loaded %v, want only owner/good", got)
	}
}
