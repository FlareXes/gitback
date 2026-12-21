package cli

import (
	"encoding/json"
	"os"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

// healthJSON is the --json flag of `gitback health`.
var healthJSON bool

// healthCmd is `gitback health`: it reports the state of an initialised
// installation (last sync, mirrors that failed or are quarantined, orphans,
// snapshots, disk space) and sets the exit status to 2 when it finds
// problems, so a schedule can alert on it. With --json it prints the report as
// data, for monitoring, and draws no rail.
//
// Unlike doctorCmd it needs the configuration to load, since there is nothing
// meaningful to report on an installation that does not exist.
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

// init registers the --json flag.
func init() {

	healthCmd.Flags().BoolVar(
		&healthJSON,
		"json",
		false,
		"Output machine-readable JSON",
	)
}
