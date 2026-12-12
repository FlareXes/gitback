package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/health"
)

func TestHealthResult(t *testing.T) {

	if err := HealthResult(&health.HealthReport{Status: "healthy"}); err != nil {
		t.Errorf("healthy report returned %v, want nil", err)
	}

	for _, status := range []string{"warning", "critical"} {
		err := HealthResult(&health.HealthReport{Status: status, Warnings: []string{"a", "b"}})

		var partial *domain.PartialError
		if !errors.As(err, &partial) {
			t.Errorf("%s report returned %v, want a *domain.PartialError", status, err)
		}
	}
}

func TestHealthResult_countsWarningsInTheRightForm(t *testing.T) {
	for _, tt := range []struct {
		warnings []string
		want     string
	}{
		{[]string{"a"}, "(1 warning)"},
		{[]string{"a", "b"}, "(2 warnings)"},
	} {
		err := HealthResult(&health.HealthReport{Status: "warning", Warnings: tt.warnings})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%d warnings: error = %v, want it to contain %q", len(tt.warnings), err, tt.want)
		}
	}
}
