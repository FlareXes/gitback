package app

import (
	"errors"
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
