package app

import (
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
