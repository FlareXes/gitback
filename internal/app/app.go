package app

import (
	"errors"
	"fmt"
	"os"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// App is one opened GitBack installation: where its files are, how it is
// configured, and the log it writes to. Create it with Open and release it
// with Close.
type App struct {
	// Config is the loaded configuration.
	Config *config.Config
	// Paths is where this installation keeps its files.
	Paths store.Paths
	// Logger is the machine-readable log (JSON lines).
	Logger *logging.Logger

	// progress receives the human-readable lines engines report. Nil
	// discards them.
	progress domain.Progress
}

// Open prepares an installation for use: it resolves the paths (home is the
// --home override, or "" for the XDG defaults), creates the directories
// GitBack owns, loads the configuration and opens the log. The mirror and
// snapshot directories must exist already (see checkStorageDir).
//
// Open does not take the lock or claim the storage directories; each
// operation does that itself, because only some of them write.
//
// Commands that must work before an installation exists (init, doctor) do
// not use Open; see Init and Doctor.
func Open(home string, progress domain.Progress) (*App, error) {
	paths, err := store.Resolve(home)
	if err != nil {
		return nil, err
	}

	if err := paths.EnsureDirs(); err != nil {
		return nil, err
	}

	cfg, err := config.Load(paths)
	if err != nil {
		return nil, err
	}

	if err := checkStorageDir("mirror", "storage.mirror_root", cfg.Storage.MirrorRoot); err != nil {
		return nil, err
	}
	if err := checkStorageDir("snapshot", "snapshot.output_directory", cfg.Snapshot.OutputDirectory); err != nil {
		return nil, err
	}

	logger, err := logging.New(paths.LogDir, paths.Home, cfg.Logging.KeepNewestFiles, cfg.Logging.DeleteAfterDays)
	if err != nil {
		return nil, err
	}

	return &App{
		Config:   cfg,
		Paths:    paths,
		Logger:   logger,
		progress: progress,
	}, nil
}

// checkStorageDir returns an error unless dir, the value of setting, is a
// directory. It never creates one: only Init does. A directory that has gone
// missing is probably on a disk that is not mounted, and creating it would
// start a second backup on whatever disk is underneath.
func checkStorageDir(name, setting, dir string) error {

	info, err := os.Stat(dir)

	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf(`%[1]s directory not found: %[3]s

If it is on an external or network disk, check that the disk is mounted.

If you changed %[2]s in config.toml, create the new directory yourself:
  mkdir -p -m 700 %[3]q
Your existing backup is not moved. It stays in the old directory`, name, setting, dir)
	}

	if err != nil {
		return fmt.Errorf("cannot access the %s directory: %w", name, err)
	}

	if !info.IsDir() {
		return fmt.Errorf("the %s directory %s is not a directory; check %s in config.toml", name, dir, setting)
	}

	return nil
}

// Close finishes the installation's log: it reports, as a warning, any log
// lines that could not be written, then closes the log file. It is safe to
// call on a nil App, so `defer a.Close()` works right after a failed Open.
func (a *App) Close() {
	if a == nil {
		return
	}

	// The log is the record of the run. If lines could not be written, say so
	// where the person is looking, because the log cannot.
	if count, err := a.Logger.WriteFailures(); count > 0 {
		a.progress.Warnf(
			"%s could not be written to %s: %v. The run is not affected, but its record is incomplete.",
			domain.Count(count, "log line", "log lines"), a.Paths.LogDir, err,
		)
	}

	if err := a.Logger.Close(); err != nil {
		a.progress.Warnf("close log file: %v", err)
	}
}

// ExampleConfig returns the documented example config.toml, with every
// setting, its default and notes on edge cases. `gitback config example`
// prints it. It needs no installation, which is why it is a function of the
// package and not of App.
func ExampleConfig() string {
	return config.Example
}
