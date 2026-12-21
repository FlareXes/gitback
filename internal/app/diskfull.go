package app

import (
	"fmt"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// fail records a failed command in the log and returns the error to give
// back to the caller. def is the command's own "failed" event, for example
// Sync.Failed.
//
// Every command's failure path goes through here, so a full disk is
// recognised in one place instead of at each of the many places that write
// files. For an ordinary error it logs def and returns err unchanged.
//
// For a full disk it logs two entries: Filesystem.DiskFull, carrying the free
// space of each volume GitBack writes to so an operator can see which one is
// short, and def itself, so every started command still has a matching
// failed entry. The returned error then names the volumes that are full and
// says the previous state files were left untouched.
func (a *App) fail(def logging.EventDef, err error) error {

	if !store.IsDiskFull(err) {
		a.Logger.Emit(def, logging.WithError(err))
		return err
	}

	volumes := []string{
		a.Paths.StateDir,
		a.Config.Storage.MirrorRoot,
		a.Config.Snapshot.OutputDirectory,
		a.Paths.LogDir,
	}

	free := make(map[string]uint64, len(volumes))
	var full []string

	for _, p := range volumes {
		if b, e := store.FreeBytes(p); e == nil {
			free[p] = b
		}
		if store.VolumeFull(p) {
			full = append(full, p)
		}
	}

	a.Logger.Emit(
		logging.Events.Filesystem.DiskFull,
		logging.WithError(err),
		logging.WithCause(domain.CauseDiskFull),
		logging.WithDetails(map[string]any{"volumes_free_bytes": free}),
	)

	a.Logger.Emit(def, logging.WithError(err), logging.WithCause(domain.CauseDiskFull))

	// A disk quota can refuse writes while every volume still reports free
	// space, so `full` may be empty; name the volume generically then.
	where := "the storage volume"
	if len(full) > 0 {
		where = strings.Join(full, ", ")
	}

	return fmt.Errorf(
		"%w (free space on %s and re-run; previous state files were left untouched)",
		err, where,
	)
}
