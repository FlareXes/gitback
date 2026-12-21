package store

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/flarexes/gitback/internal/domain"
)

// FsckState is the content of fsck.json: when each mirror last passed
// `git fsck`. It exists only so sync can skip the check on mirrors that
// were verified recently (sync.fsck_interval_days). Losing it is harmless:
// with no record, every mirror is simply checked again.
type FsckState struct {
	GeneratedAt string `json:"generated_at"`

	// Verified maps a repo key ("owner/name" or "gist/<id>") to the time
	// its mirror last passed, as domain.Wall text.
	Verified map[string]string `json:"verified"`
}

// SaveFsckState records, for each mirror key, when it last passed fsck. The
// file is replaced atomically.
func SaveFsckState(path string, now time.Time, verified map[string]time.Time) error {

	state := FsckState{
		GeneratedAt: domain.Wall(now),
		Verified:    make(map[string]string, len(verified)),
	}

	for key, at := range verified {
		state.Verified[key] = domain.Wall(at)
	}

	return AtomicWriteFile(path, 0600, func(w io.Writer) error {

		encoder := json.NewEncoder(w)
		encoder.SetIndent("", "  ")

		return encoder.Encode(state)
	})
}

// LoadFsckState reads fsck.json and returns, for each mirror key, when it
// last passed fsck. The caller uses it to decide which mirrors are due for a
// check again.
//
// A missing file returns an error satisfying errors.Is(err, os.ErrNotExist),
// which is the normal first-run case. A time that cannot be parsed is
// skipped rather than failing the whole load: that one mirror is then just
// checked again, which costs time and never correctness.
func LoadFsckState(path string) (map[string]time.Time, error) {

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open fsck state %s: %w", path, err)
	}
	defer file.Close()

	var state FsckState

	if err := json.NewDecoder(file).Decode(&state); err != nil {
		return nil, fmt.Errorf("load fsck state %s: %w", path, err)
	}

	verified := make(map[string]time.Time, len(state.Verified))

	for key, text := range state.Verified {
		if at, err := time.Parse(time.RFC3339, text); err == nil {
			verified[key] = at
		}
	}

	return verified, nil
}
