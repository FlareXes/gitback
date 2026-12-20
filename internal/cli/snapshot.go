package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

// snapshotForce is the --force flag of `gitback snapshot`.
var snapshotForce bool

// snapshotCmd is `gitback snapshot`: it archives the mirrors that the last
// sync produced into a verified, checksummed file. It refuses if that sync
// left failed mirrors, unless --force asks for a partial snapshot.
var snapshotCmd = &cobra.Command{
	Use:   "snapshot",
	Short: "Create mirror snapshot",

	RunE: func(cmd *cobra.Command, args []string) error {
		return workflow("snapshot", "snapshot saved", func(ctx context.Context, a *app.App) error {
			return a.Snapshot(ctx, snapshotForce)
		})
	},
}

func init() {

	snapshotCmd.Flags().BoolVar(
		&snapshotForce,
		"force",
		false,
		"continue snapshot creation when repository/mirror health checks fail",
	)
}
