package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/flarexes/gitback/internal/app"
	"github.com/spf13/cobra"
)

var (
	initForce       bool
	initUseEnvToken bool
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize gitback environment",
	Long: `Init walks you through GitHub token setup and creates gitback's
configuration file with default settings.

If gitback is already initialized, init refuses to run unless --force
is passed, to avoid silently overwriting your saved token and config.

By default, init prompts for a GitHub token and saves it to disk.
Pass --use-env-token to instead read the token from GITBACK_TOKEN —
init won't prompt, and nothing is written to the token file.`,

	Example: `  # First-time setup
  gitback init

  # Re-run setup, overwriting the existing config and token
  gitback init --force

  # Non-interactive setup using an environment variable
  GITBACK_TOKEN=ghp_xxx gitback init --use-env-token`,

	RunE: func(cmd *cobra.Command, args []string) error {

		result, err := app.Init(context.Background(), app.InitOptions{
			Home:      homeFlag,
			Force:     initForce,
			SaveToken: !initUseEnvToken,
			Token: func() (string, error) {
				return resolveInitToken(initUseEnvToken, bufio.NewReader(os.Stdin))
			},
		}, printLine)
		if err != nil {
			return err
		}

		fmt.Printf("Authenticated as: %s\n", result.Login)

		if initUseEnvToken {
			fmt.Println("Token source:     GITBACK_TOKEN environment variable (not saved to disk)")
		} else {
			fmt.Printf("Token file:       %s\n", result.TokenFile)
		}

		fmt.Printf("Config file:      %s\n", result.ConfigFile)

		fmt.Println("\ngitback initialized successfully")

		return nil
	},
}

// resolveInitToken determines the GitHub token to use during init,
// either by reading GITBACK_TOKEN directly (useEnvToken) or by
// prompting interactively via stdin. It deliberately touches neither
// the network nor the filesystem — callers validate the returned token
// against GitHub and decide whether to persist it — which keeps this
// function cheaply testable without mocking either.
//
// stdin is only read when useEnvToken is false; pass nil safely when
// useEnvToken is true.
func resolveInitToken(useEnvToken bool, stdin *bufio.Reader) (string, error) {

	if useEnvToken {

		token := strings.TrimSpace(os.Getenv("GITBACK_TOKEN"))

		if token == "" {
			return "", fmt.Errorf(
				"--use-env-token was set but GITBACK_TOKEN is empty or unset; export it first",
			)
		}

		return token, nil
	}

	fmt.Println("Create a GitHub Personal Access Token.")
	fmt.Println("")
	fmt.Println("Option 1: Classic PAT:")
	fmt.Println("  Scope:")
	fmt.Println("    repo")
	fmt.Println("")
	fmt.Println("Option 2: Fine-grained PAT:")
	fmt.Println("  Repository access:")
	fmt.Println("    All repositories")
	fmt.Println("")
	fmt.Println("  Permissions:")
	fmt.Println("    Contents: Read-only")
	fmt.Println("    Metadata: Read-only")
	fmt.Println("")
	fmt.Print("GitHub token: ")

	token, err := stdin.ReadString('\n')
	if err != nil {
		return "", err
	}

	token = strings.TrimSpace(token)

	if token == "" {
		return "", fmt.Errorf("github token cannot be empty")
	}

	return token, nil
}

func init() {

	initCmd.Flags().BoolVar(
		&initForce,
		"force",
		false,
		"reinitialize even if gitback is already initialized (overwrites config.toml and github.token)",
	)

	initCmd.Flags().BoolVar(
		&initUseEnvToken,
		"use-env-token",
		false,
		"read the GitHub token from GITBACK_TOKEN instead of prompting; the token is never written to disk",
	)
}
