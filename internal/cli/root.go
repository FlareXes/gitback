package cli

import (
	"errors"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/spf13/cobra"
)

// The command groups, which `gitback --help` lists under these headings.
const (
	groupSetup      = "setup"
	groupWorkflow   = "workflow"
	groupDiagnostic = "diagnostic"
)

// rootCmd is the `gitback` command itself. Every other command is added to it
// in init. SilenceUsage and SilenceErrors stop cobra printing the usage text
// and the error on a failure: the rail (rail.go) and main decide what the
// person sees, so cobra's own printing would show an error twice.
var rootCmd = &cobra.Command{
	Use:           "gitback",
	Short:         "GitHub Backup Utility",
	Long:          `GitBack is an unattended backup tool for your GitHub repositories and gists.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute parses the command line, runs the chosen command and returns its
// error, which main turns into the exit status. It is the whole interface
// between main and this package.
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

// ExitCode maps the error a command returned to an exit status: nil is
// ExitOK, a *domain.PartialError anywhere in the chain is ExitPartial, and
// anything else is ExitError. A partial result is reported by the engines
// with that error type so that a degraded run and a broken run can be told
// apart without comparing messages.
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

// init wires up the root command: the flags every command shares, the
// groups, and the commands themselves. Each command file registers its own
// flags in its own init.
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

	// A command appears under the heading of its GroupID in --help; the
	// groups are declared first and then assigned below.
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
