package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

// discoverCmd is `gitback discover`: it refreshes the lists of repositories
// and gists from GitHub. It touches no mirror, so the next sync is what
// acts on the changes.
var discoverCmd = &cobra.Command{
	Use:   "discover",
	Short: "Discover GitHub repositories",
	RunE: func(cmd *cobra.Command, args []string) error {
		return workflow("discover", "inventory updated", func(ctx context.Context, a *app.App) error {
			return a.Discover(ctx)
		})
	},
}
