package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

// runCmd is `gitback run`, the command a schedule should call: discover, sync
// and snapshot under one lock (app.Run). Its exit status is 0 for a complete
// backup, 2 when some mirrors failed, and 1 when it could not finish.
var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run the full GitBack backup workflow",
	RunE: func(cmd *cobra.Command, args []string) error {
		// The signal-wired context means Ctrl+C or a systemd stop
		// interrupts an in-flight discover/sync/snapshot step instead of
		// being ignored.
		return workflow("run", "backup complete", func(ctx context.Context, a *app.App) error {
			return a.Run(ctx)
		})
	},
}
