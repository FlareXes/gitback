package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/flarexes/gitback/internal/version"
)

// showVersion is the -v/--version flag of the root command.
var showVersion bool

// versionCmd is `gitback version`, the same output as `gitback --version`.
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print gitback version information",
	RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Printf("gitback %s\n", version.Get())
		return nil
	},
}

// init adds the --version flag to the root command and sets what the root
// command does when run on its own: print the version if asked, and
// otherwise show help, because `gitback` alone has nothing to do.
func init() {

	rootCmd.Flags().BoolVarP(
		&showVersion,
		"version",
		"v",
		false,
		"print version info",
	)

	rootCmd.RunE = func(cmd *cobra.Command, args []string) error {
		if !showVersion {
			return cmd.Help()
		}

		fmt.Printf("gitback %s\n", version.Get())

		return nil
	}
}
