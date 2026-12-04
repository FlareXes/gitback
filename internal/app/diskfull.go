package app

import (
	"fmt"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// fail records a command failure and returns the error to hand back.
//
// Every command funnels through here, so disk-full is classified in one
// place instead of at each of the many write sites that can hit it.
// A disk-full failure emits Filesystem.DiskFull (with per-volume free
// space, so an operator can see which volume) in addition to the
// command's own failed event, which keeps started/failed/completed
// accounting intact.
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

	// A quota failure can leave every volume looking fine; say so
	// generically rather than naming nothing.
	where := "the storage volume"
	if len(full) > 0 {
		where = strings.Join(full, ", ")
	}

	return fmt.Errorf(
		"%w (free space on %s and re-run; previous state files were left untouched)",
		err, where,
	)
}
