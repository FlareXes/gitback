package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

var discoverCmd = &cobra.Command{
	Use:   "discover",
	Short: "Discover GitHub repositories",
	RunE: func(cmd *cobra.Command, args []string) error {
		return workflow("discover", "inventory updated", func(ctx context.Context, a *app.App) error {
			return a.Discover(ctx)
		})
	},
}
