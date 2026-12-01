package app

import (
	"context"
	"errors"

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
// GitBack owns, loads the configuration and opens the log.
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

	// The mirror and snapshot directories are user-configured, so they are
	// created here rather than by paths.EnsureDirs().
	for _, dir := range []string{cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
		if _, err := store.CreateDirectory(dir); err != nil {
			return nil, err
		}
	}

	logger, err := logging.New(paths.LogDir, paths.Home, cfg.Logging.MinKeep, cfg.Logging.RetentionDays)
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

// Close releases the log file. It is safe to call on a nil App.
func (a *App) Close() {
	if a != nil {
		a.Logger.Close()
	}
}

// isCancelled reports whether err is (or wraps) a context cancellation.
func isCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
