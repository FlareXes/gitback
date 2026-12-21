package app

import (
	"fmt"

	"github.com/flarexes/gitback/internal/doctor"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// Problems is how many of the report's checks failed. Doctor itself never
// returns an error because of them; the caller decides what a failed check
// means for its exit status.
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

// Doctor checks the environment and the installation (tools present, paths,
// permissions, configuration, token) and returns the report. Unlike Open it
// needs no valid configuration: a missing or broken config is reported as a
// failed check, so the person sees everything that is wrong in one pass
// instead of one problem per attempt.
//
// It returns an error only when it cannot produce a report at all (the home
// directory cannot be resolved, say). Problems it finds are in the report.
// It writes nothing except the report entry in the log, and it never prunes
// old logs.
func Doctor(home string) (*DoctorResult, error) {
	paths, err := store.Resolve(home)
	if err != nil {
		return nil, err
	}

	result := &DoctorResult{Home: paths.Home}

	// If the log cannot be opened, carry on without it: doctor is what the
	// person runs when something is broken, so it must still report. A nil
	// logger discards events, so nothing below needs a special case. The two
	// zeros turn log pruning off.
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
