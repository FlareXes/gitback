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
		return withApp(func(a *app.App) error {
			report, err := a.Health()
			if err != nil {
				return err
			}

			if healthJSON {
				encoder := json.NewEncoder(os.Stdout)
				encoder.SetIndent("", "  ")
				return encoder.Encode(report)
			}

			printHealthReport(report)
			return nil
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
