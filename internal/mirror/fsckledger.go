package mirror

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// fsckLedger remembers when each mirror last passed `git fsck`, so a sync
// can skip the check on mirrors verified recently (sync.fsck_interval_days).
//
// Workers share one ledger, hence the mutex. It is read from disk when a sync
// starts and written back when it ends.
//
// It holds only "passed at T". Anything that casts doubt on a mirror (a
// failed check, a failed update, a fresh clone) deletes its entry, so a
// missing entry always means "check it". That makes the ledger safe to
// lose or to get wrong in the missing direction.
type fsckLedger struct {
	mu       sync.Mutex
	verified map[string]time.Time
}

// newFsckLedger returns an empty ledger.
func newFsckLedger() *fsckLedger {
	return &fsckLedger{verified: map[string]time.Time{}}
}

// due reports whether repo must be checked now. interval <= 0 means every
// sync, so the ledger is not even consulted.
func (l *fsckLedger) due(key string, now time.Time, interval time.Duration) bool {

	if interval <= 0 {
		return true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	at, ok := l.verified[key]

	return !ok || now.Sub(at) >= interval
}

// lastPassed returns when key last passed, and whether it ever did.
func (l *fsckLedger) lastPassed(key string) (time.Time, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	at, ok := l.verified[key]

	return at, ok
}

// passed records that key passed fsck at now.
func (l *fsckLedger) passed(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.verified[key] = now
}

// forget removes key's record, which makes it due at the next sync.
func (l *fsckLedger) forget(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	delete(l.verified, key)
}

// keepOnly drops the record of every mirror that is not in repos, so the
// ledger never holds a repository the inventory no longer lists.
func (l *fsckLedger) keepOnly(repos []domain.Repo) {
	listed := make(map[string]bool, len(repos))
	for _, repo := range repos {
		listed[repo.Key()] = true
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	for key := range l.verified {
		if !listed[key] {
			delete(l.verified, key)
		}
	}
}

// snapshot returns a copy of the ledger, safe to read while workers still
// write to it. (Not related to gitback snapshots.)
func (l *fsckLedger) snapshot() map[string]time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()

	copied := make(map[string]time.Time, len(l.verified))
	for key, at := range l.verified {
		copied[key] = at
	}

	return copied
}

// fsckInterval is how long a passed check stays valid. Zero means every
// mirror is checked on every sync.
func (e *Engine) fsckInterval() time.Duration {
	return time.Duration(e.cfg.Sync.FsckIntervalDays) * 24 * time.Hour
}

// loadFsckLedger reads the record of past checks. Anything wrong with it
// is survivable: start empty, which only means every mirror is checked.
func (e *Engine) loadFsckLedger() {

	if e.fsckInterval() <= 0 {
		return // every mirror is checked anyway, so the record is not used
	}

	verified, err := store.LoadFsckState(e.paths.FsckStateFile)

	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			e.logger.Emit(logging.Events.Mirror.FsckStateLoadFailed, logging.WithError(err))
		}
		return
	}

	e.fsck.mu.Lock()
	e.fsck.verified = verified
	e.fsck.mu.Unlock()
}

// saveFsckLedger writes the record back. A failure only costs extra checks
// at the next sync, so it is logged and never fails the run.
func (e *Engine) saveFsckLedger() {

	if e.fsckInterval() <= 0 {
		return
	}

	if err := store.SaveFsckState(e.paths.FsckStateFile, e.now(), e.fsck.snapshot()); err != nil {
		e.logger.Emit(logging.Events.Mirror.FsckStateSaveFailed, logging.WithError(err))
	}
}

// fsckIfDue runs fsck on an existing mirror unless it passed one recently
// enough, as set by sync.fsck_interval_days. It consults the ledger, and
// either logs that the check was skipped (with when it last passed) or runs
// fsckMirror and returns its result. It only decides whether to look;
// acting on a bad verdict (quarantine, recovery) is refreshMirror's job.
func (e *Engine) fsckIfDue(ctx context.Context, repo domain.Repo) error {

	now := e.now()

	if !e.fsck.due(repo.Key(), now, e.fsckInterval()) {

		at, _ := e.fsck.lastPassed(repo.Key())

		e.logger.Emit(
			logging.Events.Mirror.FsckSkipped,
			logging.WithRepo(repo),
			logging.WithDetails(map[string]any{
				"last_passed":   domain.Wall(at),
				"interval_days": e.cfg.Sync.FsckIntervalDays,
			}),
		)

		return nil
	}

	return e.fsckMirror(ctx, repo)
}
