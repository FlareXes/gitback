package mirror

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// poolEngine is an engine whose git work is replaced by fn, with an
// inventory of the given repository and gist URLs on disk.
func poolEngine(t *testing.T, workers int, repoURLs, gistURLs []string, fn SyncFunc) *Engine {
	t.Helper()

	e := newSyncEngine(t, "unused")
	e.cfg.Sync.Workers = workers
	e.cfg.GitHub.BackupGists = true
	e.syncRepo = fn

	write := func(kind domain.Kind, urls []string) {
		if err := store.WriteInventory(e.paths.Inventory(kind), inventoryOf(t, kind, urls...)); err != nil {
			t.Fatal(err)
		}
	}
	write(domain.KindRepository, repoURLs)
	write(domain.KindGist, gistURLs)

	return e
}

const (
	slowRepo = "https://github.com/owner/slow.git"
	fastRepo = "https://github.com/owner/fast.git"
	gistOne  = "https://gist.github.com/abc111.git"
	gistTwo  = "https://gist.github.com/abc222.git"
)

// The point of the shared pool: while one huge repository is still
// syncing, the other workers carry on with the gists instead of waiting.
func TestSync_gistsRunWhileASlowRepositoryIsStillSyncing(t *testing.T) {

	releaseSlow := make(chan struct{})
	gistsDone := make(chan string, 2)

	fn := func(ctx context.Context, repo domain.Repo) error {
		switch {
		case repo.Name == "slow":
			select {
			case <-releaseSlow:
			case <-time.After(10 * time.Second):
				return errors.New("test timed out waiting for the gists to run")
			}
		case repo.Kind == domain.KindGist:
			gistsDone <- repo.Name
		}
		return nil
	}

	e := poolEngine(t, 2, []string{slowRepo, fastRepo}, []string{gistOne, gistTwo}, fn)

	syncDone := make(chan error, 1)
	go func() { syncDone <- e.Sync(context.Background()) }()

	// Both gists must finish while "slow" is still blocked. With a pool
	// per kind this never happens until slow is released.
	for i := 0; i < 2; i++ {
		select {
		case <-gistsDone:
		case <-time.After(5 * time.Second):
			close(releaseSlow)
			t.Fatal("gists did not start while a repository was still syncing")
		}
	}

	close(releaseSlow)

	if err := <-syncDone; err != nil {
		t.Fatalf("Sync: %v", err)
	}
}

// Outcomes from the one pool must still land in the right list of
// mirrors.json.
func TestSync_outcomesAreSortedIntoRepositoriesAndGists(t *testing.T) {

	e := poolEngine(t, 3, []string{slowRepo, fastRepo}, []string{gistOne, gistTwo},
		func(context.Context, domain.Repo) error { return nil })

	if err := e.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}

	if len(state.Repositories) != 2 || len(state.Gists) != 2 {
		t.Fatalf("repositories = %d, gists = %d, want 2 and 2", len(state.Repositories), len(state.Gists))
	}
	for _, o := range state.Repositories {
		if o.Key == "gist/abc111" || o.Key == "gist/abc222" {
			t.Errorf("gist %q saved under repositories", o.Key)
		}
	}
	for _, o := range state.Gists {
		if o.Key != "gist/abc111" && o.Key != "gist/abc222" {
			t.Errorf("repository %q saved under gists", o.Key)
		}
	}
}

// Repositories are queued ahead of gists, so if the run is cut short it is
// the gists that are left undone.
func TestSync_repositoriesAreQueuedBeforeGists(t *testing.T) {

	var mu sync.Mutex
	var order []domain.Kind

	e := poolEngine(t, 1, []string{slowRepo, fastRepo}, []string{gistOne, gistTwo},
		func(_ context.Context, repo domain.Repo) error {
			mu.Lock()
			defer mu.Unlock()
			order = append(order, repo.Kind)
			return nil
		})

	if err := e.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	want := []domain.Kind{domain.KindRepository, domain.KindRepository, domain.KindGist, domain.KindGist}
	if len(order) != len(want) {
		t.Fatalf("order = %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Errorf("order = %v, want repositories then gists", order)
			break
		}
	}
}

// Both inventories are read before anything syncs. A missing gist
// inventory must not be discovered after every repository has been synced
// and its result thrown away.
func TestSync_aMissingGistInventoryFailsBeforeAnySyncing(t *testing.T) {

	calls := 0
	e := poolEngine(t, 2, []string{fastRepo}, nil,
		func(context.Context, domain.Repo) error { calls++; return nil })

	if err := os.Remove(e.paths.Inventory(domain.KindGist)); err != nil {
		t.Fatal(err)
	}

	err := e.Sync(context.Background())

	if !errors.Is(err, ErrNoInventory) {
		t.Fatalf("Sync() error = %v, want ErrNoInventory", err)
	}
	if calls != 0 {
		t.Errorf("%d repositories were synced before the problem was reported", calls)
	}
}

// An inventory that lists a repo twice must still give it to one worker
// once: two workers on one mirror directory would fight over its staging
// directory.
func TestSync_aRepoListedTwiceIsSyncedOnce(t *testing.T) {

	var mu sync.Mutex
	calls := map[string]int{}

	e := poolEngine(t, 3, []string{fastRepo, slowRepo, fastRepo, fastRepo}, nil,
		func(_ context.Context, repo domain.Repo) error {
			mu.Lock()
			defer mu.Unlock()
			calls[repo.Key()]++
			return nil
		})
	e.cfg.GitHub.BackupGists = false

	if err := e.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(calls) != 2 || calls["owner/fast"] != 1 || calls["owner/slow"] != 1 {
		t.Errorf("calls = %v, want owner/fast and owner/slow once each", calls)
	}

	state, err := store.LoadMirrors(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Repositories) != 2 {
		t.Errorf("recorded %d repositories, want 2", len(state.Repositories))
	}
}
