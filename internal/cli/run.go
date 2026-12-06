package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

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
