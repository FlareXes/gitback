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
	"golang.org/x/term"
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
				return resolveInitToken(initUseEnvToken, bufio.NewReader(os.Stdin), int(os.Stdin.Fd()))
			},
		}, printWarning)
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
func resolveInitToken(useEnvToken bool, stdin *bufio.Reader, stdinFD int) (string, error) {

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

	token, err := readSecretLine(stdin, stdinFD)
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

// readSecretLine reads one line without echoing it when fd is a terminal; when
// input is piped or redirected it just reads the line from in. A final line
// without a newline is accepted, so `printf %s "$TOKEN" | gitback init` works.
func readSecretLine(in *bufio.Reader, fd int) (string, error) {

	if !term.IsTerminal(fd) {
		line, err := in.ReadString('\n')
		line = strings.TrimSpace(line)

		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			return "", err
		}

		return line, nil
	}

	// ReadPassword restores the terminal when it returns, but Ctrl+C ends the
	// process before it gets the chance and would leave the person's terminal
	// silent. So catch the signal, put the terminal back ourselves, and stop.
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)

	type result struct {
		secret []byte
		err    error
	}

	done := make(chan result, 1)
	go func() {
		secret, err := term.ReadPassword(fd)
		done <- result{secret, err}
	}()

	// The Enter key is not echoed either, so end the person's line.
	defer fmt.Println()

	select {
	case <-interrupt:
		_ = term.Restore(fd, state)
		return "", errPromptInterrupted

	case r := <-done:
		return strings.TrimSpace(string(r.secret)), r.err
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
