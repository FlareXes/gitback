package app

import (
	"fmt"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/health"
	"github.com/flarexes/gitback/internal/logging"
)

// Health builds the health report for this installation (sync state,
// snapshots, quarantine, orphans, disk space) and records it in the log. The
// report is data; showing it as text or JSON is the caller's job. A report
// that finds problems is still a successful call: use HealthResult to turn it
// into an exit status.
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

// HealthResult converts a report into the error a command should return:
// nil when the status is healthy, a *domain.PartialError (exit status 2)
// when it is not, so a scheduler can alert on a degraded installation. It is
// separate from Health so the report can be shown before the status is
// decided.
func HealthResult(report *health.HealthReport) error {
	if report.Status == "healthy" {
		return nil
	}

	return &domain.PartialError{
		Summary: fmt.Sprintf("health status is %s (%s); see the report above", report.Status, domain.Count(len(report.Warnings), "warning", "warnings")),
	}
}
