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

// Run is the whole backup, and what a scheduled job runs: discover the
// repositories, sync the mirrors, then write a snapshot. It holds the lock
// once for all three steps, so no other GitBack process can run in between.
//
// A step that fails stops the run, except that failed mirrors do not: those
// mirrors keep their last good copy and the rest of the backup is still
// worth making. In that case the snapshot is forced (so it becomes a partial
// snapshot) and Run returns the *domain.PartialError at the end, which is
// exit status 2.
func (a *App) Run(ctx context.Context) error {
	return a.withLock("run", func() error {
		// Refuse up front rather than after discovery has run.
		if err := a.claimStorage(); err != nil {
			return err
		}
		if err := a.discover(ctx); err != nil {
			return err
		}

		// partial remembers the "some mirrors failed" result so it can be
		// returned after the snapshot step has run.
		var partial *domain.PartialError

		if err := a.sync(ctx); err != nil && !errors.As(err, &partial) {
			return err
		}

		// Forced: without it, failed mirrors would mean no snapshot at all.
		// With it they yield a partial snapshot, which never prunes.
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

// Discover asks GitHub which repositories and gists the token can read and
// rewrites the inventory files with the answer. It changes no mirror;
// the next Sync works from the new inventories.
func (a *App) Discover(ctx context.Context) error {
	return a.withLock("discover", func() error { return a.discover(ctx) })
}

// Sync clones, repairs or updates every mirror listed in the inventories and
// records the result in mirrors.json. It returns a *domain.PartialError when
// the run finished but some mirrors failed.
func (a *App) Sync(ctx context.Context) error {
	return a.withLock("sync", func() error { return a.sync(ctx) })
}

// Snapshot archives the mirrors into a verified, checksummed .tar.zst file.
// Without force it stops if the last sync left failed mirrors; with force it
// writes a partial snapshot anyway and returns a *domain.PartialError.
func (a *App) Snapshot(ctx context.Context, force bool) error {
	return a.withLock("snapshot", func() error { return a.snapshot(ctx, force) })
}

// withLock runs fn while holding the installation's lock, so two GitBack
// processes never work on the same files at once. command is the name that
// goes in the log. If another process holds the lock it returns that error
// without running fn.
//
// It logs run.started, with the command and the build version, before it
// tries the lock. A run that is then refused because another holds the lock
// still shows up in the log as an attempt, and every other entry of the
// invocation follows under the same run_id. The lock is released, and
// logged, when fn returns.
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

// claimStorage makes this installation the owner of its mirror and snapshot
// directories, or refuses when a different installation already owns one,
// which would otherwise mix two installations' mirrors or let one prune the
// other's snapshots. Ownership is a marker file naming the config file that
// claimed the directory. It runs before any operation writes to them.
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

// discover is Discover without the lock: it builds the discovery client
// (which needs the token), runs it, and logs started, interrupted or failed.
// An interruption is returned as it is; a failure is wrapped so the message
// says what was being done. Run calls it inside its own lock.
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

// sync is Sync without the lock. It claims the storage directories, creates
// the mirror engine (which needs the token) and runs it, logging started and
// then completed, completed-with-failures, interrupted or failed. A
// *domain.PartialError passes through unchanged so the exit status can be 2.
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

		// The sync ran to the end but some mirrors failed. That is a result,
		// not a crash, and its state is already saved; pass it up unchanged
		// so the exit status is 2.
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

// snapshot is Snapshot without the lock. It claims the storage directories
// and runs the snapshot engine, logging started and then completed,
// completed-partial, interrupted or failed, with the same pass-through of a
// *domain.PartialError as sync.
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
