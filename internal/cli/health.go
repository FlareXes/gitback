package cli

import (
	"encoding/json"
	"os"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

var healthJSON bool

// healthCmd reports the current status of an already-initialized GitBack
// installation: sync state, quarantined mirrors, snapshots, and disk
// space. Unlike doctorCmd, it requires config to load successfully —
// there's nothing meaningful to report on an uninitialized installation.
var healthCmd = &cobra.Command{
	Use:   "health",
	Short: "Show GitBack health report",

	RunE: func(cmd *cobra.Command, args []string) error {

		r := newRail("health", verboseFlag)

		// --json is for programs: no rail, and warnings from opening the
		// installation go to the plain warning line.
		progress := r.Handle
		if healthJSON {
			progress = printWarning
		}

		return withApp(progress, func(a *app.App) error {
			report, err := a.Health()
			if err != nil {
				return err
			}

			// Exit status 2 when the report found problems, so cron and
			// systemd can alert on it.
			result := app.HealthResult(report)

			if healthJSON {
				encoder := json.NewEncoder(os.Stdout)
				encoder.SetIndent("", "  ")
				if err := encoder.Encode(report); err != nil {
					return err
				}
				return result
			}

			r.Header()
			printHealthReport(r, report)

			return markReported(result)
		})
	},
}

func init() {

	healthCmd.Flags().BoolVar(
		&healthJSON,
		"json",
		false,
		"Output machine-readable JSON",
	)
}
