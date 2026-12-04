package app

import (
	"fmt"

	"github.com/flarexes/gitback/internal/doctor"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// Problems is how many checks failed. Doctor itself never fails because of
// them; the caller decides what a failed check means for its exit status.
func (r *DoctorResult) Problems() int {
	n := 0
	for _, c := range r.Report.Checks {
		if !c.Success {
			n++
		}
	}
	return n
}

// DoctorResult is what Doctor found, plus anything that went wrong while
// recording it.
type DoctorResult struct {
	// Home is the --home directory in use, or "" for the XDG defaults.
	Home string
	// Report holds one entry per check.
	Report *doctor.Report
	// Warnings are problems with doctor's own bookkeeping (for example the
	// log file could not be opened). They never stop the report.
	Warnings []string
}

// Doctor checks the environment and the installation. Unlike Open it needs
// no valid configuration: a missing or broken config is reported as a
// failed check, so the person sees everything that is wrong in one pass.
//
// It is read-only apart from appending its report to the log, so it never
// prunes old logs.
func Doctor(home string) (*DoctorResult, error) {
	paths, err := store.Resolve(home)
	if err != nil {
		return nil, err
	}

	result := &DoctorResult{Home: paths.Home}

	// Best effort: doctor must still produce a full report even when log
	// writing itself is broken. A nil logger discards events, so the rest
	// of the function needs no special case. Zero keep/retention values
	// disable pruning.
	logger, err := logging.New(paths.LogDir, paths.Home, 0, 0)
	if err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("Could not open log file: %v", err))
	}
	defer logger.Close()

	result.Report, err = doctor.Generate(paths, logger)
	if err != nil {
		return nil, err
	}

	logger.Emit(
		logging.Events.Doctor.ReportGenerated,
		logging.WithDetails(map[string]any{"report": result.Report}),
	)

	return result, nil
}
