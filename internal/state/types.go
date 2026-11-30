// internal/state/types.go

package state

import "github.com/flarexes/gitback/internal/domain"

type MirrorState struct {
	GeneratedAt     string `json:"generated_at"`
	SyncStartedAt   string `json:"sync_started_at,omitempty"`
	SyncCompletedAt string `json:"sync_completed_at,omitempty"`

	Repositories []domain.Outcome `json:"repositories"`
	Gists        []domain.Outcome `json:"gists"`
}
