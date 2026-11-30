// internal/cmd/workflow.go

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/discovery"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/filesystem"
	"github.com/flarexes/gitback/internal/lock"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/mirror"
	"github.com/flarexes/gitback/internal/ownership"
	"github.com/flarexes/gitback/internal/runtime"
	"github.com/flarexes/gitback/internal/snapshot"
)

// Runtime contains everything required to execute a GitBack command.
type Runtime struct {
	Config *config.Config
	Layout runtime.Layout
	Logger *logging.Logger
}

// isCancelled reports whether err is (or wraps) a context cancellation.
// Duplicated from internal/mirror rather than exported from there —
// three lines, not worth a cross-package dependency for.
func isCancelled(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// prepareRuntime resolves the layout, loads config, ensures directories
// exist, and opens the logger — once, shared by every command.
func prepareRuntime() (*Runtime, error) {
	layout, err := resolveLayout()
	if err != nil {
		return nil, err
	}

	if err := layout.EnsureDirs(); err != nil {
		return nil, err
	}

	cfg, err := config.Load(layout)
	if err != nil {
		return nil, err
	}

	// Mirror/snapshot dirs are user-configured, so they're ensured here
	// rather than inside layout.EnsureDirs().
	for _, dir := range []string{cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
		if _, err := filesystem.CreateDirectory(dir); err != nil {
			return nil, err
		}
	}

	logger, err := logging.New(layout.LogDir, layout.Home, cfg.Logging.MinKeep, cfg.Logging.RetentionDays)
	if err != nil {
		return nil, err
	}

	return &Runtime{
		Config: cfg,
		Layout: layout,
		Logger: logger,
	}, nil
}

func withLock(logger *logging.Logger, lockFile string, fn func() error) error {
	locker := lock.New(lockFile)

	unlock, err := locker.Acquire()
	if err != nil {
		logger.Emit(
			logging.Events.Lock.Busy,
			logging.WithError(err),
			logging.WithCause(domain.CauseLockHeld),
		)
		return err
	}

	logger.Emit(logging.Events.Lock.Acquired)
	defer func() {
		unlock()
		logger.Emit(logging.Events.Lock.Released)
	}()

	return fn()
}

// claimStorage makes this instance the owner of its mirror and snapshot
// directories, or refuses when another instance already owns one. It runs
// before any command writes to them.
func (rt *Runtime) claimStorage() error {
	for _, dir := range []string{rt.Config.Storage.MirrorRoot, rt.Config.Snapshot.OutputDirectory} {
		err := ownership.Claim(dir, rt.Layout.ConfigFile)
		if err == nil {
			continue
		}

		var conflict *ownership.ConflictError
		if !errors.As(err, &conflict) {
			return rt.fail(logging.Events.Filesystem.OwnershipFailed, err)
		}

		rt.Logger.Emit(
			logging.Events.Filesystem.OwnershipConflict,
			logging.WithError(err),
			logging.WithCause(domain.CauseConfigInvalid),
			logging.WithDetails(map[string]any{
				"directory": conflict.Dir,
				"marker":    conflict.Marker,
				"owner":     conflict.Owner,
				"this":      conflict.Self,
			}),
		)
		return err
	}
	return nil
}

func executeRun(ctx context.Context) error {
	rt, err := prepareRuntime()
	if err != nil {
		return err
	}
	defer rt.Logger.Close()

	return withLock(rt.Logger, rt.Layout.LockFile, func() error {
		// Refuse up front rather than after discovery has run.
		if err := rt.claimStorage(); err != nil {
			return err
		}
		if err := executeDiscover(ctx, rt); err != nil {
			return err
		}
		if err := executeSync(ctx, rt); err != nil {
			return err
		}
		return executeSnapshot(ctx, rt, true)
	})
}

func executeDiscover(ctx context.Context, rt *Runtime) error {
	logger := rt.Logger
	logger.Emit(logging.Events.GitHub.DiscoveryStarted)

	client, err := discovery.New(rt.Config, rt.Layout, logger)
	if err != nil {
		return err
	}

	if err := client.Discover(ctx); err != nil {

		if isCancelled(err) {
			logger.Emit(
				logging.Events.GitHub.DiscoveryInterrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		return fmt.Errorf("repository discovery failed: %w", rt.fail(logging.Events.GitHub.DiscoveryFailed, err))
	}

	return nil
}

func executeSync(ctx context.Context, rt *Runtime) error {
	if err := rt.claimStorage(); err != nil {
		return err
	}

	logger := rt.Logger
	logger.Emit(logging.Events.Sync.Started)

	engine := mirror.New(rt.Config, rt.Layout, logger)

	if err := engine.Sync(ctx); err != nil {

		if isCancelled(err) {
			logger.Emit(
				logging.Events.Sync.Interrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		return rt.fail(logging.Events.Sync.Failed, err)
	}

	logger.Emit(logging.Events.Sync.Completed)
	return nil
}

func executeSnapshot(ctx context.Context, rt *Runtime, force bool) error {
	if err := rt.claimStorage(); err != nil {
		return err
	}

	logger := rt.Logger
	logger.Emit(logging.Events.Snapshot.Started)

	engine := snapshot.New(rt.Config, rt.Layout, logger)
	if err := engine.Create(ctx, force); err != nil {

		if isCancelled(err) {
			logger.Emit(
				logging.Events.Snapshot.Interrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		return rt.fail(logging.Events.Snapshot.Failed, err)
	}

	logger.Emit(logging.Events.Snapshot.Completed)
	return nil
}
