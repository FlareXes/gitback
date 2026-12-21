// Orphan detection finds mirrors on disk that the current inventory no
// longer lists. GitBack never deletes them: `gitback health` reports them
// and the user decides.

package mirror

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// Orphans lists mirrors present on disk but absent from the current
// inventory. Names are "owner/name" for repositories and the bare ID
// for gists, sorted and de-duplicated.
type Orphans struct {
	// Live mirrors: intact backups that `gitback sync` no longer updates.
	Repositories []string
	Gists        []string

	// Quarantined mirrors: corrupt, and no longer in the inventory, so the
	// fresh clone that would normally recover them is never made.
	QuarantinedRepositories []string
	QuarantinedGists        []string
}

// quarantineTimestampSuffix matches the suffix quarantineMirror adds
// when a path is already quarantined, e.g. "name.git.2026-09-20T16-36-29Z".
var quarantineTimestampSuffix = regexp.MustCompile(`\.\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z$`)

// canonicalMirrorName strips a quarantine timestamp suffix, so every copy of
// a mirror quarantined more than once has the same name. Live mirrors never
// carry the suffix and come back unchanged.
func canonicalMirrorName(name string) string {
	return quarantineTimestampSuffix.ReplaceAllString(name, "")
}

// orphanName is how a mirror is named in an orphan report. Orphans are
// already grouped by kind (Orphans.Repositories, Orphans.Gists), so a gist
// is listed by its bare ID rather than by its Key.
func orphanName(repo domain.Repo) string {
	if repo.Kind == domain.KindGist {
		return repo.Name
	}
	return repo.Key()
}

// scanRepositoryMirrors lists every "<owner>/<name>.git" directory
// under base/repositories. A missing directory means none exist.
//
// A directory that GitBack could not have created (a character GitHub does
// not allow in a name, say) is skipped: it is not a Repo, and nothing here
// may treat it as one.
func scanRepositoryMirrors(base string) ([]domain.Repo, error) {

	dirName := domain.KindRepository.DirName()
	root := filepath.Join(base, dirName)

	owners, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var found []domain.Repo

	for _, owner := range owners {

		if !owner.IsDir() {
			continue
		}

		entries, err := os.ReadDir(filepath.Join(root, owner.Name()))
		if err != nil {
			return nil, err
		}

		for _, entry := range entries {

			name := canonicalMirrorName(entry.Name())

			// Only directories ending in .git are mirrors. This also skips
			// "<name>.git.tmp", a clone left by an interrupted run.
			if !entry.IsDir() || !strings.HasSuffix(name, ".git") {
				continue
			}

			repo, err := domain.FromRelPath(filepath.Join(dirName, owner.Name(), name))
			if err != nil {
				continue
			}

			found = append(found, repo)
		}
	}

	return found, nil
}

// scanGistMirrors lists every "<id>.git" directory under base/gists, with the
// same rules as scanRepositoryMirrors: a missing directory means none, and
// timestamped quarantine copies are folded onto their plain name.
func scanGistMirrors(base string) ([]domain.Repo, error) {

	dirName := domain.KindGist.DirName()
	root := filepath.Join(base, dirName)

	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var found []domain.Repo

	for _, entry := range entries {

		name := canonicalMirrorName(entry.Name())

		if !entry.IsDir() || !strings.HasSuffix(name, ".git") {
			continue
		}

		repo, err := domain.FromRelPath(filepath.Join(dirName, name))
		if err != nil {
			continue
		}

		found = append(found, repo)
	}

	return found, nil
}

// scanMirrors lists the mirrors of one kind under base.
func scanMirrors(base string, kind domain.Kind) ([]domain.Repo, error) {
	if kind == domain.KindGist {
		return scanGistMirrors(base)
	}
	return scanRepositoryMirrors(base)
}

// orphansIn returns the names of mirrors of one kind found under base (the
// mirror root or the quarantine root) that are not in keep, the set of repos
// the inventory lists. The names are de-duplicated and sorted, so the report
// is stable between runs.
func orphansIn(
	kind domain.Kind,
	base string,
	keep map[domain.Repo]bool,
) ([]string, error) {

	found, err := scanMirrors(base, kind)
	if err != nil {
		return nil, err
	}

	// A set: a mirror quarantined twice is two directories but one orphan.
	seen := make(map[string]struct{})

	for _, repo := range found {
		if !keep[repo] {
			seen[orphanName(repo)] = struct{}{}
		}
	}

	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)

	return names, nil
}

// findCategory finds the orphans of one kind, live and quarantined, by
// comparing the mirrors on disk with that kind's inventory file.
//
// A missing inventory returns nothing: discovery has not run, so there is
// nothing to compare against. An inventory that exists but is empty is taken
// at its word and every mirror is reported, which is accurate and often the
// first sign that the token lost access.
func findCategory(
	kind domain.Kind,
	inventoryFile string,
	mirrorRoot string,
	quarantineRoot string,
) (live []string, quarantined []string, err error) {

	listed, err := store.ReadInventory(inventoryFile, kind)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}

	// Everything the inventory still lists.
	keep := make(map[domain.Repo]bool, len(listed))
	for _, repo := range listed {
		keep[repo] = true
	}

	live, err = orphansIn(kind, mirrorRoot, keep)
	if err != nil {
		return nil, nil, err
	}

	quarantined, err = orphansIn(kind, quarantineRoot, keep)
	if err != nil {
		return nil, nil, err
	}

	return live, quarantined, nil
}

// FindOrphans reports mirrors on disk that the current inventory no
// longer lists. It never modifies anything.
//
// If one kind cannot be checked (its inventory is unreadable, say), the
// other kind's result is still returned with the error, so one bad file does
// not hide everything else.
func FindOrphans(cfg *config.Config, paths store.Paths) (Orphans, error) {

	var result Orphans
	var errs []error
	var err error

	result.Repositories, result.QuarantinedRepositories, err = findCategory(
		domain.KindRepository,
		paths.Inventory(domain.KindRepository),
		cfg.Storage.MirrorRoot,
		cfg.Mirrors().QuarantineDir(),
	)
	if err != nil {
		errs = append(errs, fmt.Errorf("repositories: %w", err))
	}

	// With gist backup off the gist inventory is no longer refreshed, so
	// comparing against it would mean nothing. CountLiveGistMirrors reports
	// those mirrors instead.
	if cfg.GitHub.BackupGists {

		result.Gists, result.QuarantinedGists, err = findCategory(
			domain.KindGist,
			paths.Inventory(domain.KindGist),
			cfg.Storage.MirrorRoot,
			cfg.Mirrors().QuarantineDir(),
		)
		if err != nil {
			errs = append(errs, fmt.Errorf("gists: %w", err))
		}
	}

	return result, errors.Join(errs...)
}

// CountLiveGistMirrors returns how many gist mirrors exist on disk,
// whatever the inventory says. `gitback health` uses it to report gist
// mirrors left behind after gist backup was turned off, a case FindOrphans
// skips because the gist inventory is then no longer kept up to date.
func CountLiveGistMirrors(cfg *config.Config) (int, error) {
	found, err := scanGistMirrors(cfg.Storage.MirrorRoot)
	if err != nil {
		return 0, err
	}
	return len(found), nil
}
