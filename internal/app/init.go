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

// verifyToken asks GitHub who a token belongs to. A variable so tests do not
// need the network.
var verifyToken = ghauth.Login

// InitOptions says how to set up a new installation.
type InitOptions struct {
	// Home is the --home override, or "" for the XDG defaults.
	Home string
	// Force allows re-initializing an installation that already exists
	// (overwriting its config and token).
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
	// ConfigFile is the configuration file that was written.
	ConfigFile string
}

// Init creates a new installation: default configuration, directories and
// (optionally) the saved token. The token is checked against GitHub before
// anything is written to disk.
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
				"gitback appears to be already initialized (found: %s); use --force to reinitialize",
				strings.Join(found, ", "),
			)
		}

		progress.Linef("[WARN] Reinitializing existing installation (found: %s)", strings.Join(found, ", "))
	}

	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}

	cfg := config.Default(paths)

	for _, dir := range []string{cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}

	token, err := opts.Token()
	if err != nil {
		return nil, err
	}

	// Validate the token before saving anything.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	login, err := verifyToken(ctx, token)
	if err != nil {
		return nil, err
	}

	if err := config.Write(paths.ConfigFile, cfg); err != nil {
		return nil, err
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

// existingInstallation reports which markers of a previous `gitback init`
// are present on disk, so init does not silently overwrite a token or data.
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
