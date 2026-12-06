package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

var syncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync repository mirrors",
	RunE: func(cmd *cobra.Command, args []string) error {
		return workflow("sync", "sync complete", func(ctx context.Context, a *app.App) error {
			return a.Sync(ctx)
		})
	},
}
