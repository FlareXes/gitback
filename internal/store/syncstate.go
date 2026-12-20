package store

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/flarexes/gitback/internal/domain"
)

// MirrorState is the content of mirrors.json: when the last sync ran and
// how each repo's sync went. `gitback health` reads it back.
type MirrorState struct {
	GeneratedAt     string `json:"generated_at"`
	SyncStartedAt   string `json:"sync_started_at,omitempty"`
	SyncCompletedAt string `json:"sync_completed_at,omitempty"`

	Repositories []domain.Outcome `json:"repositories"`
	Gists        []domain.Outcome `json:"gists"`
}

// SaveMirrors writes mirrors.json, the record of how the last sync went: when
// it started, when the last complete sync finished, and one Outcome per
// repository and gist. `gitback health` and `gitback snapshot` both read it.
//
// syncCompletedAt is when the last sync that ran to the end finished, which
// is not necessarily this one: an interrupted sync passes the previous value
// so that health does not mistake it for a fresh one. Pass the zero time
// when there has never been a complete sync, and the field is left out. The
// file is replaced atomically.
func SaveMirrors(
	path string,
	syncStartedAt time.Time,
	syncCompletedAt time.Time,
	repositories []domain.Outcome,
	gists []domain.Outcome,
) error {

	data := MirrorState{
		GeneratedAt:   domain.Wall(time.Now()),
		SyncStartedAt: domain.Wall(syncStartedAt),
		Repositories:  repositories,
		Gists:         gists,
	}

	if !syncCompletedAt.IsZero() {
		data.SyncCompletedAt = domain.Wall(syncCompletedAt)
	}

	return AtomicWriteFile(
		path,
		0600,
		func(w io.Writer) error {

			encoder := json.NewEncoder(w)
			encoder.SetIndent("", "  ")

			return encoder.Encode(data)
		},
	)
}

// LoadMirrors reads mirrors.json. A missing file satisfies
// errors.Is(err, os.ErrNotExist), which is how callers tell "no sync has run
// yet" from a damaged file.
func LoadMirrors(path string) (*MirrorState, error) {

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open mirror state %s: %w", path, err)
	}
	defer file.Close()

	var data MirrorState

	if err := json.NewDecoder(file).Decode(&data); err != nil {
		return nil, fmt.Errorf("load mirror state %s: %w", path, err)
	}

	return &data, nil
}
