package doctor

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/ghauth"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/flarexes/gitback/internal/tools"
)

// Generate runs every diagnostic it can with whatever is on disk and returns
// them as one Report. It reads only (see the package comment for the one
// exception), and it never stops at the first failure: a missing or invalid
// config is a failed check and not an error, so the person sees everything
// wrong in one run.
//
// The checks are in five groups, in this order:
//  1. Environment: the operating system, and git, tar and zstd in
//     the system directories GitBack runs them from.
//  2. Configuration: whether the file exists and whether it loads and
//     validates.
//  3. Filesystem: the token, today's log file and the state directory, which
//     come from Paths and so are checked even with no config; then the mirror
//     and snapshot directories, which are named by the config and so are
//     checked only if it loaded.
//  4. Ownership of those two directories, also only with a config.
//  5. GitHub: whether the token is accepted, and when it expires.
//
// logger may be nil (doctor can run before a log exists). The error return is
// there for the signature's sake: nothing can make Generate fail today, since
// every problem becomes a check.
func Generate(paths store.Paths, logger *logging.Logger) (*Report, error) {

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
	// Two checks on purpose: the first says whether there is a file at all,
	// the second whether it is usable, and the usual fix differs.
	// A bad config does not stop the rest; everything below that needs it
	// is guarded by cfg != nil.
	// ------------------------------------------------------------------

	report.AddCheck(
		checkFile(
			"config file",
			paths.ConfigFile,
			`Run "gitback init"`,
		),
	)

	cfg, err := config.Load(paths)

	if err != nil {

		// init is for a missing file. It does not repair one that is there.
		recommendation := `Run "gitback init"`
		if _, statErr := os.Stat(paths.ConfigFile); statErr == nil {
			recommendation = `Correct the file. "gitback config example" shows every setting.`
		}

		report.AddCheck(
			Check{
				Name:           "config validity",
				Success:        false,
				Message:        err.Error(),
				Recommendation: recommendation,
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
	// Token, log and state directory come from Paths, so they are checked
	// whether or not the config loaded.
	// ------------------------------------------------------------------

	report.AddCheck(
		checkTokenAvailable(
			paths.TokenFile,
		),
	)

	report.AddCheck(
		checkWritableFile(
			"log file",
			logging.CurrentLogFilePath(paths.LogDir),
		),
	)

	report.AddCheck(
		checkDirectory(
			"state directory",
			paths.StateDir,
		),
	)

	// These two paths are settings, so there is nothing to check until the
	// config has loaded.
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
	// Read-only: doctor reports a directory that another installation owns
	// and never claims one, which is what sync's first run would do.
	// ------------------------------------------------------------------

	if cfg != nil {
		report.AddCheck(checkOwnership("mirror ownership", cfg.Storage.MirrorRoot, paths))
		report.AddCheck(checkOwnership("snapshot ownership", cfg.Snapshot.OutputDirectory, paths))
	}

	// ------------------------------------------------------------------
	// Connectivity
	//
	// The token does not come from the config, so this runs even when the
	// config failed to load. The read error is dropped on purpose: an empty
	// token is what checkGitHubToken reports, with the advice to run init.
	// ------------------------------------------------------------------

	token, _ := config.ReadToken(paths, logger)

	report.AddChecks(checkGitHubToken(token))

	return report, nil
}

// checkOperatingSystem fails on anything but Linux. GitBack uses statfs, flock
// and other Linux system calls directly, so the check names the real
// limitation and not a symptom further on.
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

// checkExecutable passes when name is in one of the directories GitBack runs
// programs from (see package tools). It only looks the program up; it does
// not run it, so an installed but broken program passes.
func checkExecutable(name string, recommendation string) Check {

	path, found := tools.Lookup(name)

	check := Check{
		Name:    name,
		Success: found,
	}

	// Advice goes on a failed check only, so `doctor --json` never says
	// "Install Git." about a machine that has it.
	if !found {
		check.Message = fmt.Sprintf("%s not found in %s", name, strings.Join(tools.Dirs(), " or "))
		check.Recommendation = recommendation
	} else {
		check.Message = path
	}

	return check
}

// checkFile passes when path exists, of any type. It is used for the config
// file and the token file. It does not read the file or check its contents,
// so an empty or invalid file passes here; config validity and the GitHub
// check are what catch those.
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

// checkTokenAvailable passes when a token is available from GITBACK_TOKEN or
// the token file, with the environment first, the same order ReadToken uses.
// Like checkFile it checks presence only; checkGitHubToken tests whether
// GitHub accepts it.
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

// checkWritableFile passes when path can be opened for appending. It is the
// one check that writes: the open creates the file if it is missing (an empty
// log is harmless), and nothing is written to it. The path comes from
// logging.CurrentLogFilePath, so it is the file the logger would use today.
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

// checkDirectory passes when path is a directory GitBack can write to. It only
// asks the system, and writes nothing. A path that exists as a file gets its
// own message, since the usual advice, to create the directory, would not work.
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

	// Creating a file in a directory takes write (2) and search (1) permission.
	if err := syscall.Access(path, 2|1); err != nil {
		return Check{
			Name:           name,
			Success:        false,
			Message:        fmt.Sprintf("cannot write to %s: %v", path, err),
			Recommendation: "Check the owner and permissions of the directory, and that its disk is not mounted read-only.",
		}
	}

	return Check{
		Name:    name,
		Success: true,
	}
}

// checkOwnership fails when dir's ownership marker names another instance.
func checkOwnership(name, dir string, paths store.Paths) Check {

	err := store.CheckOwner(dir, paths.ConfigFile)
	if err == nil {
		return Check{Name: name, Success: true}
	}

	return Check{
		Name:    name,
		Success: false,
		Message: err.Error(),
		Recommendation: "Point this instance at a directory it owns, or delete the " +
			store.OwnerMarkerName + " file if the other instance is retired.",
	}
}

// checkGitHubToken tests the token against GitHub and returns one or two
// checks: "github authentication", and "github token expiration" when GitHub
// says when the token expires.
//
// The authentication check calls the API as the token's own user and gives up
// after 30 seconds, so a stalled connection is a failed check and not a hang.
// A failure is described by ghauth.Diagnose when it recognises the error (a
// rejected token); otherwise the raw error is shown. An empty token is a
// failed check that says to run init. The expiry check is left out when
// GitHub reports no expiry, which is the case for classic tokens.
func checkGitHubToken(token string) []Check {

	if token == "" {
		return []Check{{
			Name:           "github authentication",
			Success:        false,
			Recommendation: `Run "gitback init"`,
			Message:        "GitHub token is not set.",
		}}
	}

	client, err := ghauth.NewClient(token)
	if err != nil {
		return []Check{{
			Name:           "github authentication",
			Success:        false,
			Message:        err.Error(),
			Recommendation: "Verify the GitHub token and its permissions.",
		}}
	}

	// A stalled connection must show up as a failed check, not a hung doctor.
	authCtx, cancelAuth := context.WithTimeout(context.Background(), 30*time.Second)
	_, resp, authErr := client.Users.Get(authCtx, "")
	cancelAuth()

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

// expiryCheck turns a token's expiry status into a check: failed when the
// token has expired or expires within ghauth.WarnWindow, passed with the date
// otherwise. The message uses ghauth.DescribeExpiry so doctor and the log word
// it the same way.
func expiryCheck(status ghauth.ExpiryStatus, expiresAt time.Time) Check {

	const name = "github token expiration"

	switch status {

	case ghauth.Expired:
		return Check{
			Name:           name,
			Success:        false,
			Message:        "token " + ghauth.DescribeExpiry(expiresAt, time.Now()),
			Recommendation: "Generate a new token and run `gitback init --force` (or `gitback init --use-env-token`).",
		}

	case ghauth.ExpiringSoon:
		return Check{
			Name:           name,
			Success:        false,
			Message:        "token " + ghauth.DescribeExpiry(expiresAt, time.Now()),
			Recommendation: "Generate a replacement token before this one expires, then run `gitback init --force`.",
		}

	default: // ghauth.ExpiryOK
		return Check{
			Name:    name,
			Success: true,
			Message: fmt.Sprintf("expires on %s", domain.HumanDate(expiresAt)),
		}
	}
}
