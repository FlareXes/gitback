package app

import (
	"fmt"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/health"
	"github.com/flarexes/gitback/internal/logging"
)

// Health builds the health report for this installation and records it in
// the log. Rendering the report (text or JSON) is the caller's job.
func (a *App) Health() (*health.HealthReport, error) {
	report, err := health.Generate(a.Config, a.Paths)
	if err != nil {
		return nil, err
	}

	// Every health check is logged for later auditing, whatever format the
	// caller shows it in.
	a.Logger.Emit(
		logging.Events.Health.HealthReport,
		logging.WithDetails(map[string]any{"report": report}),
	)

	return report, nil
}

// HealthResult is the exit-status view of a report: nil when healthy, a
// *domain.PartialError when the report found problems. Call it after the
// report has been shown.
func HealthResult(report *health.HealthReport) error {
	if report.Status == "healthy" {
		return nil
	}

	return &domain.PartialError{
		Summary: fmt.Sprintf("health status is %s (%s); see the report above", report.Status, domain.Count(len(report.Warnings), "warning", "warnings")),
	}
}
