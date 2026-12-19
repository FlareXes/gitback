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
// Workers run in parallel and all record into the same ledger, hence the
// mutex. The ledger is read from disk when a sync starts and written back
// when it ends, so it survives between runs. It only ever holds good news,
// "passed at T": anything that casts doubt on a mirror (a failed check, a
// failed update, a fresh clone) deletes its entry, which makes the mirror
// due again at the next sync. A missing entry always means "check it".
type fsckLedger struct {
	mu       sync.Mutex
	verified map[string]time.Time
}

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

func (l *fsckLedger) passed(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.verified[key] = now
}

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
		return // the record is not used, so do not read it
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

// fsckIfDue runs the integrity check on an existing mirror unless it
// passed one recently enough. Everything that follows a verdict (quarantine,
// recovery) is the caller's business; this only decides whether to look.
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
