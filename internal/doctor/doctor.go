// internal/doctor/doctor.go
// Package doctor provides health check and diagnostic functionality.

package doctor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/clock"
	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/ownership"
	rt "github.com/flarexes/gitback/internal/runtime"
	"github.com/google/go-github/v88/github"
)

// Generate runs every diagnostic doctor is able to run given whatever state
// is currently on disk. Nothing here requires a valid config — a missing
// or invalid config is reported as a failed check, not a hard error, so
// the rest of the checks still run and the user gets a full picture of
// what's wrong in one pass.
func Generate(layout rt.Layout, logger *logging.Logger) (*Report, error) {

	report := &Report{}

	// ------------------------------------------------------------------
	// Environment
	//
	// Prerequisites independent of any GitBack installation.
	// ------------------------------------------------------------------

	report.AddCheck(
		checkOperatingSystem(),
	)

	report.AddChecks(
		checkEnvironment(),
	)

	// ------------------------------------------------------------------
	// Configuration
	//
	// A missing/invalid config is reported as a failed check, not a
	// reason to stop — everything else below is layout-based and can
	// still be checked without it.
	// ------------------------------------------------------------------

	report.AddCheck(
		checkFile(
			"config file",
			layout.ConfigFile,
			`Run "gitback init"`,
		),
	)

	cfg, err := config.Load(layout)

	if err != nil {

		report.AddCheck(
			Check{
				Name:           "config validity",
				Success:        false,
				Message:        err.Error(),
				Recommendation: `Run "gitback init"`,
			},
		)

	} else {

		report.AddCheck(
			Check{
				Name:    "config validity",
				Success: true,
			},
		)
	}

	// ------------------------------------------------------------------
	// Filesystem
	//
	// Token, log, and state dir come from Layout, so they're checked
	// regardless of whether config loaded successfully.
	// ------------------------------------------------------------------

	report.AddCheck(
		checkTokenAvailable(
			layout.TokenFile,
		),
	)

	report.AddCheck(
		checkWritableFile(
			"log file",
			logging.CurrentLogFilePath(layout.LogDir),
		),
	)

	report.AddCheck(
		checkDirectory(
			"state directory",
			layout.StateDir,
		),
	)

	// Mirror/snapshot directories are user-configured, so these can only
	// run once config has actually loaded.
	if cfg != nil {

		report.AddCheck(
			checkDirectory(
				"mirror directory",
				cfg.Storage.MirrorRoot,
			),
		)

		report.AddCheck(
			checkDirectory(
				"snapshot directory",
				cfg.Snapshot.OutputDirectory,
			),
		)
	}

	// ------------------------------------------------------------------
	// Ownership
	//
	// Read-only: doctor reports a directory another instance owns but
	// never claims one.
	// ------------------------------------------------------------------

	if cfg != nil {
		report.AddCheck(checkOwnership("mirror ownership", cfg.Storage.MirrorRoot, layout))
		report.AddCheck(checkOwnership("snapshot ownership", cfg.Snapshot.OutputDirectory, layout))
	}

	// ------------------------------------------------------------------
	// Connectivity
	//
	// ReadToken checks GITBACK_TOKEN and the token file independently of
	// config, so this still runs even if config failed to load.
	// ------------------------------------------------------------------

	token, _ := config.ReadToken(layout, logger)

	report.AddChecks(checkGitHubToken(token))

	return report, nil
}

func checkOperatingSystem() Check {

	if runtime.GOOS != "linux" {

		return Check{
			Name:    "operating system",
			Success: false,
			Message: fmt.Sprintf(
				"%s is not currently supported",
				runtime.GOOS,
			),
			Recommendation: "Run GitBack on Linux.",
		}
	}

	return Check{
		Name:    "operating system",
		Success: true,
	}
}

// checkEnvironment verifies runtime dependencies that are independent
// of the current GitBack installation.
func checkEnvironment() []Check {

	return []Check{
		checkExecutable(
			"git",
			"Install Git.",
		),
		checkExecutable(
			"tar",
			"Install tar.",
		),
		checkExecutable(
			"zstd",
			"Install zstd.",
		),
	}
}

func checkExecutable(name string, recommendation string) Check {

	_, err := exec.LookPath(name)

	check := Check{
		Name:           name,
		Success:        err == nil,
		Recommendation: recommendation,
	}

	if err != nil {
		check.Message = err.Error()
	}

	return check
}

func checkFile(name string, path string, recommendation string) Check {

	_, err := os.Stat(path)

	check := Check{
		Name:    name,
		Success: err == nil,
	}

	if err != nil {
		check.Message = err.Error()
		check.Recommendation = recommendation
	}

	return check
}

// checkTokenAvailable reports whether a GitHub token is available from
// either GITBACK_TOKEN or the token file.
func checkTokenAvailable(tokenFile string) Check {

	if strings.TrimSpace(os.Getenv("GITBACK_TOKEN")) != "" {
		return Check{
			Name:    "github token",
			Success: true,
			Message: "using GITBACK_TOKEN environment variable",
		}
	}

	return checkFile(
		"github token",
		tokenFile,
		`Run "gitback init", or set GITBACK_TOKEN`,
	)
}

func checkWritableFile(name string, path string) Check {

	file, err := os.OpenFile(
		path,
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0600,
	)

	if err == nil {
		file.Close()
	}

	check := Check{
		Name:    name,
		Success: err == nil,
	}

	if err != nil {
		check.Message = err.Error()
		check.Recommendation = "Ensure the file path is writable and the parent directory exists."
	}

	return check
}

func checkDirectory(name, path string) Check {

	info, err := os.Stat(path)

	if err != nil {
		return Check{
			Name:    name,
			Success: false,
			Message: err.Error(),
			Recommendation: fmt.Sprintf(
				"Ensure the directory exists and is accessible: %s",
				path,
			),
		}
	}

	if !info.IsDir() {
		return Check{
			Name:    name,
			Success: false,
			Message: "path exists but is not a directory.",
			Recommendation: fmt.Sprintf(
				"Replace it with a directory: %s",
				path,
			),
		}
	}

	return Check{
		Name:    name,
		Success: true,
	}
}

// checkOwnership fails when dir's ownership marker names another instance.
func checkOwnership(name, dir string, layout rt.Layout) Check {

	err := ownership.Check(dir, layout.ConfigFile)
	if err == nil {
		return Check{Name: name, Success: true}
	}

	return Check{
		Name:    name,
		Success: false,
		Message: err.Error(),
		Recommendation: "Point this instance at a directory it owns, or delete the " +
			ownership.MarkerName + " file if the other instance is retired.",
	}
}

func checkGitHubToken(token string) []Check {

	if token == "" {
		return []Check{{
			Name:           "github authentication",
			Success:        false,
			Recommendation: `Run "gitback init"`,
			Message:        "GitHub token is not set.",
		}}
	}

	client, err := github.NewClient(github.WithAuthToken(token))
	if err != nil {
		return []Check{{
			Name:           "github authentication",
			Success:        false,
			Message:        err.Error(),
			Recommendation: "Verify the GitHub token and its permissions.",
		}}
	}

	_, resp, authErr := client.Users.Get(context.Background(), "")

	authCheck := Check{
		Name:           "github authentication",
		Success:        authErr == nil,
		Recommendation: "Verify the GitHub token and its permissions.",
	}

	if authErr != nil {

		authCheck.Message = authErr.Error()

		if msg, ok := ghauth.Diagnose(authErr, resp); ok {
			authCheck.Message = msg
		}
	}

	checks := []Check{authCheck}

	if status, expiresAt := ghauth.CheckExpiration(resp); status != ghauth.NoExpiryInfo {
		checks = append(checks, expiryCheck(status, expiresAt))
	}

	return checks
}

func expiryCheck(status ghauth.ExpiryStatus, expiresAt time.Time) Check {

	const name = "github token expiration"

	switch status {

	case ghauth.Expired:
		return Check{
			Name:           name,
			Success:        false,
			Message:        fmt.Sprintf("token expired on %s", clock.HumanDate(expiresAt)),
			Recommendation: "Generate a new token and run `gitback init --force` (or `gitback init --use-env-token`).",
		}

	case ghauth.ExpiringSoon:
		days := int(time.Until(expiresAt).Hours() / 24)
		return Check{
			Name:           name,
			Success:        false,
			Message:        fmt.Sprintf("token expires on %s (in %d day(s))", clock.HumanDate(expiresAt), days),
			Recommendation: "Generate a replacement token before this one expires, then run `gitback init --force`.",
		}

	default: // ghauth.ExpiryOK
		return Check{
			Name:    name,
			Success: true,
			Message: fmt.Sprintf("expires on %s", clock.HumanDate(expiresAt)),
		}
	}
}
