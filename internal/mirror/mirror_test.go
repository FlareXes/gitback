package mirror

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// TestCloneMirror_interrupted_leavesTargetMissing is a regression test
// for the root cause behind repeated quarantine cycles during testing:
// an interrupted clone previously left a half-written, genuinely
// corrupt directory directly at target, which the next sync's fsck
// correctly (but expensively) detected as corruption. Staging the
// clone means an interrupted run leaves target simply absent instead.
func TestCloneMirror_interrupted_leavesTargetMissing(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	target := e.mirrorPath(testRepo)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled before cloneMirror even starts

	err := e.cloneMirror(ctx, testRepo)
	if err == nil {
		t.Fatal("expected an error for an already-cancelled clone")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}

	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Errorf("target %s should not exist after an interrupted clone, stat err = %v", target, statErr)
	}

	if _, statErr := os.Stat(target + ".tmp"); !os.IsNotExist(statErr) {
		t.Errorf("staging directory %s should be cleaned up, stat err = %v", target+".tmp", statErr)
	}
}

// TestCloneMirror_success_activatesAtTarget confirms the normal case
// still works: a successful clone ends up at target, not stuck in
// staging.
func TestCloneMirror_success_activatesAtTarget(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	target := e.mirrorPath(testRepo)

	if err := e.cloneMirror(context.Background(), testRepo); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(target, "HEAD")); err != nil {
		t.Errorf("expected a valid mirror at %s, stat err = %v", target, err)
	}

	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("staging directory should not remain after success, stat err = %v", err)
	}
}

// TestCloneMirror_staleStagingDirectory_isRemovedBeforeCloning guards
// the cleanup step explicitly: a .tmp directory left by some earlier
// interrupted attempt must not interfere with the next one.
func TestCloneMirror_staleStagingDirectory_isRemovedBeforeCloning(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	target := e.mirrorPath(testRepo)
	staging := target + ".tmp"

	// Simulate leftover partial state from a previous interrupted clone.
	if err := os.MkdirAll(filepath.Join(staging, "garbage"), 0700); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := e.cloneMirror(context.Background(), testRepo); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(target, "HEAD")); err != nil {
		t.Errorf("expected a valid mirror at %s despite stale staging dir, stat err = %v", target, err)
	}
}

// A sync that finishes with failed mirrors is a result, not a crash: the
// state file is written and the error is a *domain.PartialError, so `run`
// can go on to a partial snapshot and the command can exit with status 2.
func TestSync_failedMirrorsReturnPartialError(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)

	// One repository that clones, one whose remote does not exist.
	good := "https://github.com/owner/good.git"
	bad := "https://github.com/owner/bad.git"
	if err := store.WriteInventory(e.paths.Inventory(domain.KindRepository), inventoryOf(t, domain.KindRepository, good, bad)); err != nil {
		t.Fatal(err)
	}
	// Discovery writes the gist inventory too, even when it is empty.
	if err := store.WriteInventory(e.paths.Inventory(domain.KindGist), nil); err != nil {
		t.Fatal(err)
	}
	e.cfg.Sync.RetryAttempts = 1
	e.remoteURL = func(r domain.Repo) string {
		if r.Name == "bad" {
			return filepath.Join(t.TempDir(), "does-not-exist.git")
		}
		return remote
	}

	err := e.Sync(context.Background())

	var partial *domain.PartialError
	if !errors.As(err, &partial) {
		t.Fatalf("Sync() error = %v, want a *domain.PartialError", err)
	}
	if !strings.Contains(partial.Error(), "1 mirror failed") {
		t.Errorf("message = %q, want it to say 1 mirror failed", partial.Error())
	}

	// State is saved even though the run was partial.
	state, loadErr := store.LoadMirrors(e.paths.MirrorsStateFile)
	if loadErr != nil {
		t.Fatalf("state not saved: %v", loadErr)
	}
	if len(state.Repositories) != 2 {
		t.Errorf("state holds %d repositories, want 2", len(state.Repositories))
	}
}

func TestUpdateArgs_pruneOnlyWhenAsked(t *testing.T) {
	has := func(args []string, want string) bool {
		for _, a := range args {
			if a == want {
				return true
			}
		}
		return false
	}

	if has(updateArgs("/m", "u", false), "--prune") {
		t.Error("--prune present although prune is off")
	}
	if !has(updateArgs("/m", "u", true), "--prune") {
		t.Error("--prune missing although prune is on")
	}
}

func TestCloneArgs_endOptionsBeforeTheURL(t *testing.T) {
	got := cloneArgs("--upload-pack=evil", "/m/a.git.tmp")

	want := []string{"clone", "--mirror", "--", "--upload-pack=evil", "/m/a.git.tmp"}
	if len(got) != len(want) {
		t.Fatalf("args = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("args = %v, want %v", got, want)
		}
	}
}

// A missing inventory means discovery has not run. Sync must fail, and must
// not touch mirrors.json: an exit-0 run that overwrote the state with zero
// repositories would make a never-synced install look healthy.
func TestSync_missingInventoryIsAnErrorAndKeepsState(t *testing.T) {

	e := newSyncEngine(t, "unused")

	// A state file from an earlier real sync.
	earlier := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	err := store.SaveMirrors(e.paths.MirrorsStateFile, earlier, earlier, []domain.Outcome{
		{Key: "owner/kept", LastSuccess: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(e.paths.MirrorsStateFile)
	if err != nil {
		t.Fatal(err)
	}

	// No inventory file is written.
	err = e.Sync(context.Background())

	if !errors.Is(err, ErrNoInventory) {
		t.Fatalf("Sync() error = %v, want ErrNoInventory", err)
	}
	if !strings.Contains(err.Error(), "gitback discover") {
		t.Errorf("error %q does not tell the person what to run", err)
	}

	after, readErr := os.ReadFile(e.paths.MirrorsStateFile)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(after) != string(before) {
		t.Error("mirrors.json was rewritten by a sync that never started")
	}
}

// An inventory that exists but lists nothing is a real discovery result
// (an account with no gists, say). It is not an error.
func TestSync_emptyInventoryIsNotAnError(t *testing.T) {

	e := newSyncEngine(t, "unused")
	e.cfg.GitHub.BackupGists = false

	if err := store.WriteInventory(e.paths.Inventory(domain.KindRepository), nil); err != nil {
		t.Fatal(err)
	}

	if err := e.Sync(context.Background()); err != nil {
		t.Fatalf("Sync() with an empty inventory = %v, want nil", err)
	}
}

// Every git call needs the token, so an engine without one must not be
// built: the run would otherwise fail every repository one by one.
func TestNew_noToken_isRefused(t *testing.T) {
	t.Setenv("GITBACK_TOKEN", "")

	cfg, paths := orphanFixture(t, nil)
	if err := os.Remove(paths.TokenFile); err != nil {
		t.Fatal(err)
	}

	e, err := New(cfg, paths, nil, nil)
	if err == nil {
		t.Fatalf("New succeeded without a token: %v", e)
	}
	if !strings.Contains(err.Error(), "github token not configured") {
		t.Errorf("error = %q, want it to say the token is not configured", err)
	}
}
