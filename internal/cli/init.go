package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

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

	fmt.Println("Create a GitHub Personal Access Token. GitBack only reads, so give it read access only.")
	fmt.Println("")
	fmt.Println("Option 1 (recommended): Fine-grained PAT")
	fmt.Println("  Repository access:")
	fmt.Println("    All repositories")
	fmt.Println("")
	fmt.Println("  Permissions:")
	fmt.Println("    Contents: Read-only")
	fmt.Println("    Metadata: Read-only")
	fmt.Println("")
	fmt.Println("Option 2: Classic PAT")
	fmt.Println("  Scope:")
	fmt.Println("    repo   (broader than needed: it also allows writing to every repository you can access)")
	fmt.Println("")
	fmt.Print("GitHub token (input is hidden): ")

	token, err := readSecretLine(stdin)
	if err != nil {
		return "", err
	}

	if token == "" {
		return "", fmt.Errorf("github token cannot be empty")
	}

	return token, nil
}

// errPromptInterrupted means the person pressed Ctrl+C at a prompt.
var errPromptInterrupted = errors.New("interrupted")

// readSecretLine reads one line of input without echoing it when standard
// input is a terminal; when it is piped or redirected it just reads the line.
// A final line without a newline is accepted, so `printf %s "$TOKEN" |
// gitback init` works.
//
// Echo is switched off for the read only, and restored on every way out,
// including Ctrl+C: GitBack handles the signal itself during the read so the
// person's terminal is never left silent.
func readSecretLine(in *bufio.Reader) (string, error) {

	restore, hidden := disableEcho(int(os.Stdin.Fd()))
	if hidden {
		defer restore()

		// The person's Enter key is not echoed either, so end their line.
		defer fmt.Println()
	}

	type result struct {
		line string
		err  error
	}

	done := make(chan result, 1)
	go func() {
		line, err := in.ReadString('\n')
		done <- result{line, err}
	}()

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)

	select {
	case <-interrupt:
		return "", errPromptInterrupted
	case r := <-done:
		line := strings.TrimSpace(r.line)

		if r.err != nil && (!errors.Is(r.err, io.EOF) || line == "") {
			return "", r.err
		}

		return line, nil
	}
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
