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

// initCmd is `gitback init`: first-time setup. It asks app.Init to create the
// directories and the default config, and to verify and (unless
// --use-env-token) save the GitHub token. It prints a short summary instead
// of drawing a rail, because setup is a one-off and the token prompt has to
// own the terminal.
var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize gitback environment",
	Long: `Init walks you through GitHub token setup and creates gitback's
configuration file with default settings.

If gitback is already initialized, init refuses to run unless --force
is passed, to avoid silently overwriting your saved token. An existing
config.toml is always kept.

By default, init prompts for a GitHub token and saves it to disk.
Pass --use-env-token to instead read the token from GITBACK_TOKEN —
init won't prompt, and nothing is written to the token file.`,

	Example: `  # First-time setup
  gitback init

  # Replace the token, for example when it has expired
  gitback init --force

  # Non-interactive setup using an environment variable
  GITBACK_TOKEN=ghp_xxx gitback init --use-env-token`,

	RunE: func(cmd *cobra.Command, args []string) error {

		// context.Background(), not runCancelable: init waits on a prompt
		// and a short network call, and a signal there ends the process
		// directly (readSecretLine restores the terminal first).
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

// resolveInitToken returns the GitHub token for init. With useEnvToken it
// reads GITBACK_TOKEN and fails if that is empty; otherwise it prints the
// instructions for creating a token and prompts for it, reading from stdin
// (without echo when stdin is a terminal, see readSecretLine).
//
// It does not touch the network or the filesystem: app.Init verifies the
// token with GitHub and decides whether to save it. That also keeps this
// function testable without either. stdin and stdinFD are used only when
// useEnvToken is false, so nil and 0 are fine otherwise.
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

// readSecretLine reads one line of secret input. When fd is a terminal it
// turns echo off while the person types; when input is piped or redirected it
// just reads a line from in. A final line without a newline is accepted, so
// `printf %s "$TOKEN" | gitback init` works. Ctrl+C at the prompt returns
// errPromptInterrupted and leaves the terminal as it was found.
func readSecretLine(in *bufio.Reader, fd int) (string, error) {

	if !term.IsTerminal(fd) {
		line, err := in.ReadString('\n')
		line = strings.TrimSpace(line)

		if err != nil && (!errors.Is(err, io.EOF) || line == "") {
			return "", err
		}

		return line, nil
	}

	// ReadPassword turns echo off and restores it when it returns, but a
	// Ctrl+C would end the process before that and leave the person's
	// terminal silent. So catch the signal, restore the terminal ourselves,
	// and stop.
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)

	// ReadPassword blocks and cannot be cancelled, so it runs in its own
	// goroutine and the select below waits for it or for a signal.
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

// init registers the flags of `gitback init`.
func init() {

	initCmd.Flags().BoolVar(
		&initForce,
		"force",
		false,
		"replace the saved token of an existing installation (config.toml is kept)",
	)

	initCmd.Flags().BoolVar(
		&initUseEnvToken,
		"use-env-token",
		false,
		"read the GitHub token from GITBACK_TOKEN instead of prompting; the token is never written to disk",
	)
}
