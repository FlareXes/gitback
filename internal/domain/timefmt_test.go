package domain

import (
	"strings"
	"testing"
	"time"
)

func TestFileStamp_isUTCWhateverTheLocation(t *testing.T) {

	ist := time.FixedZone("IST", 5*3600+30*60)
	at := time.Date(2026, 9, 28, 11, 26, 16, 0, ist)

	if got, want := FileStamp(at), "2026-09-28T05-56-16Z"; got != want {
		t.Errorf("FileStamp = %q, want %q", got, want)
	}
}

// Snapshot retention sorts these as text, so text order must be time order.
func TestFileStamp_sortsChronologically(t *testing.T) {

	earlier := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	later := time.Date(2026, 10, 12, 1, 2, 3, 0, time.UTC)

	if strings.Compare(FileStamp(earlier), FileStamp(later)) >= 0 {
		t.Errorf("%q should sort before %q", FileStamp(earlier), FileStamp(later))
	}
}

func TestWall_keepsLocalTimeWithOffset(t *testing.T) {

	ist := time.FixedZone("IST", 5*3600+30*60)
	at := time.Date(2026, 9, 28, 11, 26, 16, 0, ist)

	if got, want := Wall(at), "2026-09-28T11:26:16+05:30"; got != want {
		t.Errorf("Wall = %q, want %q", got, want)
	}
}

func TestHumanDate(t *testing.T) {

	at := time.Date(2026, 10, 12, 8, 0, 0, 0, time.UTC)

	if got, want := HumanDate(at), "Mon, Oct 12 2026"; got != want {
		t.Errorf("HumanDate = %q, want %q", got, want)
	}
}

func TestParseFileStamp_roundTrips(t *testing.T) {

	at := time.Date(2026, 9, 28, 5, 56, 16, 0, time.UTC)

	got, err := ParseFileStamp(FileStamp(at))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(at) {
		t.Errorf("ParseFileStamp(FileStamp(t)) = %v, want %v", got, at)
	}

	if _, err := ParseFileStamp("not-a-stamp"); err == nil {
		t.Error("ParseFileStamp accepted text that is not a stamp")
	}
}
