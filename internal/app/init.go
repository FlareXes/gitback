package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/store"
)

// verifyToken asks GitHub which account a token belongs to; a token that
// GitHub rejects is an error. It is a variable so tests do not need the
// network.
var verifyToken = ghauth.Login

// InitOptions says how to set up a new installation.
type InitOptions struct {
	// Home is the --home override, or "" for the XDG defaults.
	Home string
	// Force allows running on an installation that already exists. Its token
	// is replaced; its config.toml is kept as it is.
	Force bool
	// SaveToken is true when the token should be written to the token file.
	// It is false when the token comes from GITBACK_TOKEN, whose whole point
	// is that GitBack never stores it.
	SaveToken bool
	// Token supplies the GitHub token. It is called after the existing
	// installation check, so a person who is refused is never prompted.
	Token func() (string, error)
}

// InitResult describes a finished initialization.
type InitResult struct {
	// Login is the GitHub account the token belongs to.
	Login string
	// TokenFile is where the token was saved; "" when it was not saved.
	TokenFile string
	// ConfigFile is the installation's configuration file.
	ConfigFile string
}

// Init creates a new installation, or replaces the token of an existing one.
// In order, it:
//
//  1. Refuses if one already exists, unless opts.Force is set.
//  2. Obtains the token (this is where a person is prompted).
//  3. Verifies the token with GitHub.
//  4. Creates the default config.toml and its storage directories, unless
//     there is a config.toml already.
//  5. Writes the token file, if opts.SaveToken is set.
//  6. Loads the configuration back, to prove it is valid.
//
// The order is deliberate. The existing-installation check comes first so a
// refused person is never asked for a token, and nothing is written until the
// token has been verified, so a mistyped token leaves no half-made
// installation behind.
func Init(ctx context.Context, opts InitOptions, progress domain.Progress) (*InitResult, error) {
	paths, err := store.Resolve(opts.Home)
	if err != nil {
		return nil, err
	}

	found, err := existingInstallation(paths)
	if err != nil {
		return nil, err
	}

	if len(found) > 0 {
		if !opts.Force {
			return nil, fmt.Errorf(
				"gitback appears to be already initialized (found: %s); use --force to replace the token",
				strings.Join(found, ", "),
			)
		}

		progress.Warnf("Updating the existing installation (found: %s)", strings.Join(found, ", "))
	}

	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}

	token, err := opts.Token()
	if err != nil {
		return nil, err
	}

	// A bounded wait: init is interactive and a hung request would look
	// like a frozen program.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	login, err := verifyToken(ctx, token)
	if err != nil {
		return nil, err
	}

	// An existing config.toml is never changed: a new token says nothing about
	// the settings.
	if _, err := os.Stat(paths.ConfigFile); os.IsNotExist(err) {
		cfg := config.Default(paths)

		for _, dir := range []string{cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return nil, fmt.Errorf("mkdir %s: %w", dir, err)
			}
		}

		if err := config.Write(paths.ConfigFile, cfg); err != nil {
			return nil, err
		}
	}

	result := &InitResult{Login: login, ConfigFile: paths.ConfigFile}

	if opts.SaveToken {
		// Atomic and owner-only whatever was there before: os.WriteFile keeps
		// the mode of an existing file, so re-running init over a token file
		// someone had loosened would leave the new token readable too.
		err := store.AtomicWriteFile(paths.TokenFile, 0600, func(w io.Writer) error {
			_, err := io.WriteString(w, token+"\n")
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("save token: %w", err)
		}
		result.TokenFile = paths.TokenFile
	}

	if _, err := config.Load(paths); err != nil {
		return nil, fmt.Errorf("post-init validation failed: %w", err)
	}

	return result, nil
}

// existingInstallation returns a label for each file a previous
// `gitback init` or run would have left (config, token, mirror state,
// inventories) that exists now, so Init can refuse instead of silently
// overwriting a token or data. A file whose existence cannot be determined
// (a permission error, say) is an error, not "absent".
func existingInstallation(paths store.Paths) ([]string, error) {
	candidates := []struct {
		label string
		path  string
	}{
		{"config file", paths.ConfigFile},
		{"github token", paths.TokenFile},
		{"mirror state", paths.MirrorsStateFile},
		{"repository inventory", paths.Inventory(domain.KindRepository)},
		{"gist inventory", paths.Inventory(domain.KindGist)},
	}

	var found []string

	for _, c := range candidates {
		_, err := os.Stat(c.path)
		if err == nil {
			found = append(found, c.label)
			continue
		}
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("check %s: %w", c.label, err)
		}
	}

	return found, nil
}
