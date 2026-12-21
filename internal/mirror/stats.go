package mirror

import (
	"fmt"
	"strings"
	"sync/atomic"
)

// syncStats counts what one sync did to the mirrors it handled. Workers
// add to it concurrently, hence the atomics. It answers the question the
// per-mirror outcome cannot: of the mirrors that succeeded, how many
// actually had anything new?
//
// Only successes are counted. A failed mirror is already named in the
// outcomes, and "cloned" or "updated" would be untrue of it.
type syncStats struct {
	cloned    atomic.Int64 // no mirror existed, a new one was made
	updated   atomic.Int64 // an existing mirror received new refs or commits
	unchanged atomic.Int64 // an existing mirror was current already
	recovered atomic.Int64 // a corrupt mirror was quarantined and re-cloned
}

// reset zeroes the counters; the engine is reused and each Sync starts clean.
func (s *syncStats) reset() {
	s.cloned.Store(0)
	s.updated.Store(0)
	s.unchanged.Store(0)
	s.recovered.Store(0)
}

// describe is the one-line summary for a person: "1 cloned · 2 updated · 4
// unchanged". Recovered mirrors are mentioned only when there were any,
// because they deserve to stand out.
func (s *syncStats) describe() string {

	parts := []string{
		fmt.Sprintf("%d cloned", s.cloned.Load()),
		fmt.Sprintf("%d updated", s.updated.Load()),
		fmt.Sprintf("%d unchanged", s.unchanged.Load()),
	}

	if n := s.recovered.Load(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d recovered from corruption", n))
	}

	return strings.Join(parts, " · ")
}
