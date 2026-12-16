package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/flarexes/gitback/internal/discovery"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/mirror"
	"github.com/flarexes/gitback/internal/snapshot"
	"github.com/flarexes/gitback/internal/store"
	"github.com/flarexes/gitback/internal/version"
)

// This file holds the four workflow operations. Each public one follows the
// same shape: take the lock, then run the matching unexported step, which
// claims the storage directories, logs started/completed (or failed /
// interrupted), and calls the engine.
//
// Run takes the lock once and chains the steps, so nothing can slip in
// between discovery and snapshot.

// Run is the whole backup: discover, sync, then a forced snapshot.
func (a *App) Run(ctx context.Context) error {
	return a.withLock("run", func() error {
		// Refuse up front rather than after discovery has run.
		if err := a.claimStorage(); err != nil {
			return err
		}
		if err := a.discover(ctx); err != nil {
			return err
		}

		// Some failed mirrors do not stop the run: they keep their last good
		// copy, and the rest of the backup is still worth making. The result
		// is remembered and returned last, so the exit status says "partial".
		var partial *domain.PartialError

		if err := a.sync(ctx); err != nil && !errors.As(err, &partial) {
			return err
		}

		// Forced, so that failed mirrors yield a partial snapshot (which never
		// prunes) instead of no snapshot at all.
		if err := a.snapshot(ctx, true); err != nil {
			var snapshotPartial *domain.PartialError
			if !errors.As(err, &snapshotPartial) {
				return err
			}
			if partial == nil {
				partial = snapshotPartial
			}
		}

		if partial != nil {
			return partial
		}
		return nil
	})
}

// Discover refreshes the repository and gist inventories from GitHub.
func (a *App) Discover(ctx context.Context) error {
	return a.withLock("discover", func() error { return a.discover(ctx) })
}

// Sync updates every mirror to match its inventory.
func (a *App) Sync(ctx context.Context) error {
	return a.withLock("sync", func() error { return a.sync(ctx) })
}

// Snapshot archives the mirrors. With force it carries on when the health
// checks find failed mirrors; without it, it stops.
func (a *App) Snapshot(ctx context.Context, force bool) error {
	return a.withLock("snapshot", func() error { return a.snapshot(ctx, force) })
}

// withLock runs fn while holding the installation's lock, so two GitBack
// processes never work on the same files at once.
//
// It first logs run.started with the command's name and the build's
// version. That comes before the lock on purpose: an attempt that is then
// refused because another run holds the lock should still show up in the
// log as an attempt, and every other entry of the invocation follows it
// under the same run_id.
func (a *App) withLock(command string, fn func() error) error {

	a.Logger.Emit(
		logging.Events.Run.Started,
		logging.WithDetails(map[string]any{
			"command": command,
			"version": version.Get(),
		}),
	)

	locker := store.NewLocker(a.Paths.LockFile)

	unlock, err := locker.Acquire()
	if err != nil {
		a.Logger.Emit(
			logging.Events.Lock.Busy,
			logging.WithError(err),
			logging.WithCause(domain.CauseLockHeld),
		)
		return err
	}

	a.Logger.Emit(logging.Events.Lock.Acquired)
	defer func() {
		unlock()
		a.Logger.Emit(logging.Events.Lock.Released)
	}()

	return fn()
}

// claimStorage makes this instance the owner of its mirror and snapshot
// directories, or refuses when another instance already owns one. It runs
// before any operation writes to them.
func (a *App) claimStorage() error {
	for _, dir := range []string{a.Config.Storage.MirrorRoot, a.Config.Snapshot.OutputDirectory} {
		err := store.ClaimOwner(dir, a.Paths.ConfigFile)
		if err == nil {
			continue
		}

		var conflict *store.OwnerConflictError
		if !errors.As(err, &conflict) {
			return a.fail(logging.Events.Filesystem.OwnershipFailed, err)
		}

		a.Logger.Emit(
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

func (a *App) discover(ctx context.Context) error {
	a.Logger.Emit(logging.Events.GitHub.DiscoveryStarted)

	client, err := discovery.New(a.Config, a.Paths, a.Logger, a.progress)
	if err != nil {
		return a.fail(logging.Events.GitHub.DiscoveryFailed, err)
	}

	if err := client.Discover(ctx); err != nil {
		if domain.IsCancelled(err) {
			a.Logger.Emit(
				logging.Events.GitHub.DiscoveryInterrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		return fmt.Errorf("repository discovery failed: %w", a.fail(logging.Events.GitHub.DiscoveryFailed, err))
	}

	return nil
}

func (a *App) sync(ctx context.Context) error {
	if err := a.claimStorage(); err != nil {
		return err
	}

	a.Logger.Emit(logging.Events.Sync.Started)

	engine, err := mirror.New(a.Config, a.Paths, a.Logger, a.progress)
	if err != nil {
		return a.fail(logging.Events.Sync.Failed, err)
	}

	if err := engine.Sync(ctx); err != nil {
		if domain.IsCancelled(err) {
			a.Logger.Emit(
				logging.Events.Sync.Interrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		// The sync ran to the end but some mirrors failed: a result, not a
		// crash. State is saved; pass it up unchanged for exit status 2.
		var partial *domain.PartialError
		if errors.As(err, &partial) {
			a.Logger.Emit(logging.Events.Sync.CompletedWithFailures)
			return err
		}

		return a.fail(logging.Events.Sync.Failed, err)
	}

	a.Logger.Emit(logging.Events.Sync.Completed)
	return nil
}

func (a *App) snapshot(ctx context.Context, force bool) error {
	if err := a.claimStorage(); err != nil {
		return err
	}

	a.Logger.Emit(logging.Events.Snapshot.Started)

	engine := snapshot.New(a.Config, a.Paths, a.Logger, a.progress)
	if err := engine.Create(ctx, force); err != nil {
		if domain.IsCancelled(err) {
			a.Logger.Emit(
				logging.Events.Snapshot.Interrupted,
				logging.WithError(err),
				logging.WithCause(domain.CauseCancelled),
			)
			return err
		}

		var partial *domain.PartialError
		if errors.As(err, &partial) {
			a.Logger.Emit(logging.Events.Snapshot.CompletedPartial)
			return err
		}

		return a.fail(logging.Events.Snapshot.Failed, err)
	}

	a.Logger.Emit(logging.Events.Snapshot.Completed)
	return nil
}
