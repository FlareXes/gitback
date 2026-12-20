package cli

import (
	"fmt"

	"github.com/flarexes/gitback/internal/app"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/spf13/cobra"
)

// doctorCmd is `gitback doctor`: it checks that this machine and this
// installation can run GitBack, and lists each check with its fix when it
// fails. It works before `gitback init` and with a broken config, because
// that is when it is needed. A failed check makes the exit status 1.
var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Validate gitback environment",

	RunE: func(cmd *cobra.Command, args []string) error {

		result, err := app.Doctor(homeFlag)
		if err != nil {
			return err
		}

		r := newRail("doctor", verboseFlag)
		r.Header()

		// Only a relocated instance names its home; default output is unchanged.
		if result.Home != "" {
			r.Section("Instance", levelPlain, "")
			r.Row("Home", result.Home)
			r.EndSection()
		}

		if len(result.Warnings) > 0 {
			r.Section("Warnings", levelPlain, "")
			for _, w := range result.Warnings {
				r.Text(r.Mark(levelWarn, "!") + " " + w)
			}
			r.EndSection()
		}

		problems := result.Problems()

		if problems > 0 {
			r.Section("Checks", levelBad, fmt.Sprintf("%d failed", problems))
		} else {
			r.Section("Checks", levelOK, "ok")
		}

		for _, check := range result.Report.Checks {

			if check.Success {
				r.Text(r.Mark(levelOK, "ok") + "  " + check.Name)
				continue
			}

			r.Text(r.Mark(levelBad, "x ") + "  " + check.Name)

			if check.Message != "" {
				r.Text("      " + r.Dim("reason") + "  " + check.Message)
			}
			if check.Recommendation != "" {
				r.Text("      " + r.Dim("fix") + "     " + check.Recommendation)
			}
		}

		r.EndSection()

		// Doctor exists to say whether GitBack can work here. A failed check
		// means it cannot, which is an error (status 1), not a degraded run.
		var failure error
		if problems > 0 {
			failure = fmt.Errorf("doctor found %s", domain.Count(problems, "problem", "problems"))
		}

		return r.Verdict(failure, "all checks passed")
	},
}
