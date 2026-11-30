// internal/mirror/orphans.go
//
// Orphan detection: finds mirrors on disk that the current inventory (`gitback discover`)
// no longer lists. GitBack never deletes these. They are only reported,
// via `gitback health`, and the user decides what to do.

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
	"github.com/flarexes/gitback/internal/runtime"
	"github.com/flarexes/gitback/internal/state"
)

// Orphans lists mirrors present on disk but absent from the current
// inventory. Names are "owner/name" for repositories and the bare ID
// for gists, sorted and de-duplicated.
type Orphans struct {
	// Live mirrors: intact backups that `gitback sync` no longer updates.
	Repositories []string
	Gists        []string

	// Quarantined mirrors: corrupt, and their upstream is gone too, so
	// automatic recovery (a fresh clone) can never happen.
	QuarantinedRepositories []string
	QuarantinedGists        []string
}

// quarantineTimestampSuffix matches the suffix quarantineMirror adds
// when a path is already quarantined, e.g. "name.git.2026-09-20T16-36-29Z".
var quarantineTimestampSuffix = regexp.MustCompile(`\.\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z$`)

// canonicalMirrorName strips a quarantine timestamp suffix so a mirror
// quarantined more than once maps to one canonical name. It is a no-op
// for live mirrors, which never carry the suffix.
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
// A directory whose name could not be a mirror GitBack created (a
// character GitHub does not allow in a name, say) is skipped: it is not
// a Repo, and nothing here may treat it as one.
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

			// Only directories named *.git are mirrors; this also skips
			// leftovers like "<name>.git.tmp" from an interrupted recovery.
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

// scanGistMirrors lists every "<id>.git" directory under base/gists.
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

// orphansIn returns the sorted, de-duplicated names of mirrors of one kind
// under base that are not in keep.
func orphansIn(
	kind domain.Kind,
	base string,
	keep map[domain.Repo]bool,
) ([]string, error) {

	found, err := scanMirrors(base, kind)
	if err != nil {
		return nil, err
	}

	// A set, because a mirror quarantined twice appears twice on disk
	// but is one logical orphan.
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

// findCategory finds orphans for one category (repositories or gists),
// both live and quarantined, against that category's inventory file.
//
// A missing inventory returns no orphans and no error: discovery hasn't
// run, so there is nothing to compare against. An inventory that exists
// but is empty is compared as-is, so every mirror is reported. That is
// accurate, and usually a useful signal (e.g. the token lost access).
func findCategory(
	kind domain.Kind,
	inventoryFile string,
	mirrorRoot string,
	quarantineRoot string,
) (live []string, quarantined []string, err error) {

	listed, err := state.ReadInventory(inventoryFile, kind)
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
// If a category can't be checked (e.g. its inventory is unreadable),
// the other category's results are still returned alongside a non-nil
// error, so one bad file doesn't hide everything else.
func FindOrphans(cfg *config.Config, layout runtime.Layout) (Orphans, error) {

	var result Orphans
	var errs []error
	var err error

	result.Repositories, result.QuarantinedRepositories, err = findCategory(
		domain.KindRepository,
		layout.RepositoryInventoryFile,
		cfg.Storage.MirrorRoot,
		cfg.QuarantineDir(),
	)
	if err != nil {
		errs = append(errs, fmt.Errorf("repositories: %w", err))
	}

	// With gist backup disabled the gist inventory isn't refreshed, so
	// there is no reliable current truth to compare gists against.
	if cfg.GitHub.BackupGists {

		result.Gists, result.QuarantinedGists, err = findCategory(
			domain.KindGist,
			layout.GistInventoryFile,
			cfg.Storage.MirrorRoot,
			cfg.QuarantineDir(),
		)
		if err != nil {
			errs = append(errs, fmt.Errorf("gists: %w", err))
		}
	}

	return result, errors.Join(errs...)
}

// CountLiveGistMirrors returns how many gist mirrors currently exist on
// disk, regardless of the inventory. Used by gitback health to report
// leftover gist mirrors when gist backup has been disabled. Unlike
// FindOrphans, this deliberately does not compare against the
// inventory, since a disabled category's inventory isn't being kept
// current at all.
func CountLiveGistMirrors(cfg *config.Config) (int, error) {
	found, err := scanGistMirrors(cfg.Storage.MirrorRoot)
	if err != nil {
		return 0, err
	}
	return len(found), nil
}
