package mirror

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// inventoryOf parses clone URLs into the Repos an inventory file holds.
func inventoryOf(t *testing.T, kind domain.Kind, urls ...string) []domain.Repo {
	t.Helper()

	var repos []domain.Repo
	for _, url := range urls {
		repo, err := domain.ParseCloneURL(kind, url)
		if err != nil {
			t.Fatalf("setup: %v", err)
		}
		repos = append(repos, repo)
	}
	return repos
}

// orphanFixture returns a Config/Paths over a disposable tree with a GitHub
// token on file, as a real run has (New refuses to build an engine without
// one). A nil repoInventory means the inventory file is never written;
// otherwise it is a list of repository clone URLs.
func orphanFixture(t *testing.T, repoInventory []string) (*config.Config, store.Paths) {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	// WriteInventory doesn't create its parent directory; real callers
	// always go through paths.EnsureDirs() first.
	if err := os.MkdirAll(paths.StateDir, 0700); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := os.WriteFile(paths.TokenFile, []byte("test-token\n"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if repoInventory != nil {
		if err := store.WriteInventory(paths.Inventory(domain.KindRepository), inventoryOf(t, domain.KindRepository, repoInventory...)); err != nil {
			t.Fatalf("setup: %v", err)
		}
	}

	return &cfg, paths
}

// newEngine builds an engine over the fixture's tree, failing the test if
// it cannot.
func newEngine(t *testing.T, cfg *config.Config, paths store.Paths) *Engine {
	t.Helper()

	e, err := New(cfg, paths, nil, nil)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	return e
}

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatalf("setup: %v", err)
	}
}

// A mirror on disk that the inventory doesn't list is exactly what this
// feature exists to surface.
func TestFindOrphans_liveMirrorNotInInventory_isReported(t *testing.T) {

	cfg, paths := orphanFixture(t, []string{"https://github.com/owner/listed.git"})
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "owner", "listed.git"))
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "owner", "unlisted.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if want := []string{"owner/unlisted"}; !reflect.DeepEqual(got.Repositories, want) {
		t.Errorf("Repositories = %v, want %v", got.Repositories, want)
	}
}

// Guards against sync and orphan detection drifting apart. A mirror
// placed exactly where sync would put it must never be called an
// orphan, or every healthy mirror would be reported as one.
func TestFindOrphans_mirrorAtSyncPath_isNotOrphan(t *testing.T) {

	url := "https://github.com/owner/listed.git"
	cfg, paths := orphanFixture(t, []string{url})

	repo := inventoryOf(t, domain.KindRepository, url)[0]
	mkdirAll(t, newEngine(t, cfg, paths).mirrorPath(repo))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Repositories) != 0 {
		t.Errorf("Repositories = %v, want none", got.Repositories)
	}
}

// A quarantined copy that collided earlier carries a timestamp suffix.
// It must still match its still-listed repo, and an unlisted one must
// still be reported under its canonical name.
func TestFindOrphans_quarantineTimestampSuffix_matchesCanonicalName(t *testing.T) {

	cfg, paths := orphanFixture(t, []string{"https://github.com/owner/still-exists.git"})
	q := filepath.Join(cfg.Mirrors().QuarantineDir(), "repositories", "owner")
	mkdirAll(t, filepath.Join(q, "still-exists.git.2026-09-20T16-36-29Z"))
	mkdirAll(t, filepath.Join(q, "gone.git.2026-09-20T16-36-29Z"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if want := []string{"owner/gone"}; !reflect.DeepEqual(got.QuarantinedRepositories, want) {
		t.Errorf("QuarantinedRepositories = %v, want %v", got.QuarantinedRepositories, want)
	}
}

// Without an inventory (discover hasn't run) nothing can be compared,
// so nothing may be reported. Otherwise every mirror looks orphaned.
func TestFindOrphans_missingInventory_reportsNothing(t *testing.T) {

	cfg, paths := orphanFixture(t, nil)
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "owner", "anything.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Repositories) != 0 {
		t.Errorf("Repositories = %v, want none when inventory is missing", got.Repositories)
	}
}

// With gist backup disabled the gist inventory isn't refreshed, so gists
// must not be reported even if a stale inventory says otherwise.
func TestFindOrphans_backupGistsDisabled_ignoresGists(t *testing.T) {

	cfg, paths := orphanFixture(t, nil)
	cfg.GitHub.BackupGists = false

	if err := store.WriteInventory(paths.Inventory(domain.KindGist), inventoryOf(t, domain.KindGist, "https://gist.github.com/listed.git")); err != nil {
		t.Fatalf("setup: %v", err)
	}
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindGist), "unlisted.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Gists) != 0 {
		t.Errorf("Gists = %v, want none with BackupGists disabled", got.Gists)
	}
}

// Quarantine sits inside mirror_root, so a quarantined copy must never be
// mistaken for a live mirror: it belongs in the quarantine list only.
func TestFindOrphans_quarantinedCopyIsNotALiveOrphan(t *testing.T) {

	cfg, paths := orphanFixture(t, []string{"https://github.com/owner/other.git"})
	mkdirAll(t, filepath.Join(cfg.Mirrors().QuarantineDir(), "repositories", "owner", "broken.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(got.Repositories) != 0 {
		t.Errorf("Repositories = %v, want none: a quarantined copy is not a live mirror", got.Repositories)
	}
	if want := []string{"owner/broken"}; !reflect.DeepEqual(got.QuarantinedRepositories, want) {
		t.Errorf("QuarantinedRepositories = %v, want %v", got.QuarantinedRepositories, want)
	}
}

// Two owners' repositories with the same name are two mirrors. Before the
// Repo type they shared one short name, so listing one hid the other.
func TestFindOrphans_sameNameDifferentOwner_areDistinct(t *testing.T) {

	cfg, paths := orphanFixture(t, []string{"https://github.com/alice/utils.git"})
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "alice", "utils.git"))
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "bob", "utils.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []string{"bob/utils"}; !reflect.DeepEqual(got.Repositories, want) {
		t.Errorf("Repositories = %v, want %v", got.Repositories, want)
	}
}

// A directory GitHub could never have produced is not a mirror, so it is
// neither synced nor reported as an orphan.
func TestFindOrphans_unrepresentableDirectoryName_isIgnored(t *testing.T) {

	cfg, paths := orphanFixture(t, []string{"https://github.com/alice/utils.git"})
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "alice", "utils.git"))
	mkdirAll(t, filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "alice", "has space.git"))

	got, err := FindOrphans(cfg, paths)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Repositories) != 0 {
		t.Errorf("Repositories = %v, want none", got.Repositories)
	}
}
