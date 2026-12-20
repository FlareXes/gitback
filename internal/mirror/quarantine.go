package mirror

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// quarantineMirror moves a corrupt mirror out of the live tree into the
// quarantine tree, which has the same layout, and returns its new path. It
// is a rename, so it is instant and keeps all the data. The copy stays until
// a verified replacement exists (see recoverCorruptMirror).
//
// If the mirror was already quarantined before and is still there, that
// earlier copy is kept and this one gets a timestamp suffix, so quarantine
// never overwrites unresolved data.
func (e *Engine) quarantineMirror(repo domain.Repo) (string, error) {

	target := e.mirrorPath(repo)
	e.logger.Emit(logging.Events.Mirror.QuarantineStarted, logging.WithRepo(repo))

	// The quarantine tree has the same shape as the live tree.
	quarantinePath := e.cfg.Mirrors().Quarantined(repo)

	if _, err := store.CreateDirectory(
		filepath.Dir(quarantinePath),
	); err != nil {

		return "", fmt.Errorf(
			"create quarantine directory: %w",
			err,
		)
	}

	// An earlier quarantined copy of this mirror is still unresolved, so do
	// not overwrite it: the new one gets a timestamp suffix.
	if _, err := os.Stat(quarantinePath); err == nil {

		quarantinePath += "." + domain.FileStamp(e.now())
	}

	if err := os.Rename(target, quarantinePath); err != nil {

		e.logger.Emit(
			logging.Events.Mirror.QuarantineFailed,
			logging.WithRepo(repo),
			logging.WithError(err),
		)

		return "", err
	}

	e.logger.Emit(
		logging.Events.Mirror.QuarantineCompleted,
		logging.WithRepo(repo),
		logging.WithDetails(map[string]any{
			"quarantine_path": quarantinePath,
		}),
	)

	return quarantinePath, nil
}

// cleanupQuarantine removes every quarantined copy of repo's mirror: the
// plain "name.git" and any "name.git.<timestamp>" copies left by repeated
// quarantines. It runs after the live mirror has been verified, when the
// quarantined data has served its purpose. Nothing quarantined is not an
// error. Errors are collected so one stuck copy does not stop the rest, and
// the logged entry lists what was removed.
func (e *Engine) cleanupQuarantine(repo domain.Repo) error {

	quarantined := e.cfg.Mirrors().Quarantined(repo)

	// All copies of one mirror sit side by side, so one listing finds them.
	dir := filepath.Dir(quarantined)
	base := filepath.Base(quarantined)

	entries, err := os.ReadDir(dir)
	if err != nil {

		// The normal case: nothing was ever quarantined under this owner.
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}

	var removed []string
	var errs []error

	for _, entry := range entries {

		// canonicalMirrorName strips a timestamp suffix, so this matches
		// "x.git" and "x.git.<timestamp>" but not "x.git.bak" or another
		// mirror. Only GitBack's own copies are deleted.
		if !entry.IsDir() || canonicalMirrorName(entry.Name()) != base {
			continue
		}

		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			errs = append(errs, err)
			continue
		}

		removed = append(removed, entry.Name())
	}

	if len(removed) > 0 {
		e.logger.Emit(
			logging.Events.Mirror.QuarantineCleanupCompleted,
			logging.WithRepo(repo),
			logging.WithDetails(map[string]any{"removed": removed}),
		)
	}

	return errors.Join(errs...)
}

// CountQuarantined reports how many distinct mirrors have a quarantined
// copy, split into repositories and gists. A mirror quarantined more than
// once leaves several entries on disk but counts once. It lives here, next
// to the code that chooses quarantine paths, so the count cannot drift from
// what quarantineMirror produces.
//
// If one kind cannot be read, the other is still counted and the error is
// returned with the partial result.
func CountQuarantined(cfg *config.Config) (repositories int, gists int, err error) {

	root := cfg.Mirrors().QuarantineDir()

	var errs []error

	found, scanErr := scanRepositoryMirrors(root)
	if scanErr != nil {
		errs = append(errs, fmt.Errorf("repositories: %w", scanErr))
	}
	repositories = countDistinct(found)

	found, scanErr = scanGistMirrors(root)
	if scanErr != nil {
		errs = append(errs, fmt.Errorf("gists: %w", scanErr))
	}
	gists = countDistinct(found)

	return repositories, gists, errors.Join(errs...)
}

// countDistinct counts unique mirrors. scan already folded timestamped
// quarantine copies onto their canonical name, so equal Repos are one mirror.
func countDistinct(found []domain.Repo) int {

	seen := make(map[domain.Repo]struct{}, len(found))

	for _, repo := range found {
		seen[repo] = struct{}{}
	}

	return len(seen)
}
