package cli

import (
	"errors"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/spf13/cobra"
)

const (
	groupSetup      = "setup"
	groupWorkflow   = "workflow"
	groupDiagnostic = "diagnostic"
)

var rootCmd = &cobra.Command{
	Use:           "gitback",
	Short:         "GitHub Backup Utility",
	Long:          `GitBack is an unattended backup tool for your GitHub repositories and gists.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() error {
	return rootCmd.Execute()
}

// Exit statuses. A scheduler (cron, systemd) can alert on anything but 0,
// and tell a broken run from a degraded one.
const (
	ExitOK      = 0 // everything worked
	ExitError   = 1 // the command could not do its job
	ExitPartial = 2 // it ran to the end, but some mirrors failed or health found problems
)

// ExitCode is the exit status for the error a command returned.
func ExitCode(err error) int {
	var partial *domain.PartialError

	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &partial):
		return ExitPartial
	default:
		return ExitError
	}
}

func init() {

	rootCmd.PersistentFlags().StringVar(
		&homeFlag, "home", "",
		"keep all GitBack data (config, state, mirrors, snapshots, logs) under `DIR` (env: GITBACK_HOME)",
	)

	// No shorthand: -v is already --version on the root command.
	rootCmd.PersistentFlags().BoolVar(
		&verboseFlag, "verbose", false,
		"show every mirror while syncing, not only the ones that changed or failed",
	)

	rootCmd.AddGroup(
		&cobra.Group{ID: groupSetup, Title: "Setup Commands:"},
		&cobra.Group{ID: groupWorkflow, Title: "Workflow Commands:"},
		&cobra.Group{ID: groupDiagnostic, Title: "Diagnostic Commands:"},
	)

	initCmd.GroupID = groupSetup
	configCmd.GroupID = groupSetup

	runCmd.GroupID = groupWorkflow
	discoverCmd.GroupID = groupWorkflow
	syncCmd.GroupID = groupWorkflow
	snapshotCmd.GroupID = groupWorkflow

	doctorCmd.GroupID = groupDiagnostic
	healthCmd.GroupID = groupDiagnostic
	versionCmd.GroupID = groupDiagnostic

	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(discoverCmd)
	rootCmd.AddCommand(syncCmd)
	rootCmd.AddCommand(snapshotCmd)
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(doctorCmd)
	rootCmd.AddCommand(healthCmd)
	rootCmd.AddCommand(versionCmd)
}
