// internal/cmd/diskfull.go

package cmd

import (
	"fmt"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/filesystem"
	"github.com/flarexes/gitback/internal/logging"
)

// fail records a command failure and returns the error to hand back.
//
// Every command funnels through here, so disk-full is classified in one
// place instead of at each of the many write sites that can hit it.
// A disk-full failure emits Filesystem.DiskFull (with per-volume free
// space, so an operator can see which volume) in addition to the
// command's own failed event, which keeps started/failed/completed
// accounting intact.
func (rt *Runtime) fail(def logging.EventDef, err error) error {

	if !filesystem.IsDiskFull(err) {
		rt.Logger.Emit(def, logging.WithError(err))
		return err
	}

	volumes := []string{
		rt.Paths.StateDir,
		rt.Config.Storage.MirrorRoot,
		rt.Config.Snapshot.OutputDirectory,
		rt.Paths.LogDir,
	}

	free := make(map[string]uint64, len(volumes))
	var full []string

	for _, p := range volumes {
		if b, e := filesystem.FreeBytes(p); e == nil {
			free[p] = b
		}
		if filesystem.VolumeFull(p) {
			full = append(full, p)
		}
	}

	rt.Logger.Emit(
		logging.Events.Filesystem.DiskFull,
		logging.WithError(err),
		logging.WithCause(domain.CauseDiskFull),
		logging.WithDetails(map[string]any{"volumes_free_bytes": free}),
	)

	rt.Logger.Emit(def, logging.WithError(err), logging.WithCause(domain.CauseDiskFull))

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
