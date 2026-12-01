package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
)

// The exit status is what cron and systemd see, so it is pinned here.
func TestExitCode(t *testing.T) {

	tests := []struct {
		name string
		err  error
		want int
	}{
		{"success", nil, ExitOK},
		{"plain error", errors.New("boom"), ExitError},
		{"partial result", &domain.PartialError{Summary: "3 mirrors failed"}, ExitPartial},
		{"partial result, wrapped", fmt.Errorf("run: %w", &domain.PartialError{Summary: "x"}), ExitPartial},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ExitCode(tt.err); got != tt.want {
				t.Errorf("ExitCode(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestExitCodesAreDocumented(t *testing.T) {
	// 0, 1, 2 are part of the public contract (README, schedulers).
	if ExitOK != 0 || ExitError != 1 || ExitPartial != 2 {
		t.Errorf("exit codes changed: %d %d %d", ExitOK, ExitError, ExitPartial)
	}
}
