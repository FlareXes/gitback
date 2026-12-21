package doctor

// Check is the result of one diagnostic. The fields are also the keys of
// `gitback doctor --json`.
type Check struct {
	// Name says what was checked ("git", "mirror directory").
	Name string `json:"name"`

	// Success is whether the check passed. One failed check makes the doctor
	// command exit 1. A check that cannot run (the directory checks without a
	// config) is left out of the list and counts for nothing.
	Success bool `json:"success"`

	// Message is the detail, usually the underlying error of a failed check.
	// A passing check may use it for a note, such as which token source won.
	Message string `json:"message,omitempty"`

	// Recommendation is what to do about a failure. It is set only on a failed
	// check, so reading it from a passing one never gives advice for a
	// problem that is not there.
	Recommendation string `json:"recommendation,omitempty"`
}

// Report is the complete result of a doctor run: the checks in the order they
// ran, which is also the order they are shown.
type Report struct {
	Checks []Check `json:"checks"`
}

// AddCheck appends a single diagnostic result to the report.
func (r *Report) AddCheck(check Check) {
	r.Checks = append(r.Checks, check)
}

// AddChecks appends multiple diagnostic results to the report.
func (r *Report) AddChecks(checks []Check) {
	r.Checks = append(r.Checks, checks...)
}
