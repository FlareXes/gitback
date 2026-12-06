package mirror

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// pushNewBranch gives the remote something new, the way a push to GitHub
// would, by committing in the work tree makeRemote left next to it.
func pushNewBranch(t *testing.T, remote, branch string) {
	t.Helper()

	work := filepath.Join(filepath.Dir(remote), "work")

	if err := os.WriteFile(filepath.Join(work, branch+".txt"), []byte(branch), 0600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"-C", work, "add", "."},
		{"-C", work, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-m", branch},
		{"-C", work, "push", remote, "HEAD:refs/heads/" + branch},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// The counts must tell a sync that fetched something from one that found
// everything current: clone, then nothing new, then a push, then nothing
// new again.
func TestSyncStats_cloneUnchangedUpdated(t *testing.T) {

	remote := makeRemote(t)
	e := newSyncEngine(t, remote)
	ctx := context.Background()

	counts := func() (cloned, updated, unchanged int64) {
		return e.stats.cloned.Load(), e.stats.updated.Load(), e.stats.unchanged.Load()
	}
	step := func(wantCloned, wantUpdated, wantUnchanged int64, what string) {
		t.Helper()
		if err := e.syncMirror(ctx, testRepo); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		c, u, n := counts()
		if c != wantCloned || u != wantUpdated || n != wantUnchanged {
			t.Fatalf("after %s: cloned/updated/unchanged = %d/%d/%d, want %d/%d/%d",
				what, c, u, n, wantCloned, wantUpdated, wantUnchanged)
		}
	}

	step(1, 0, 0, "first sync (clone)")
	step(1, 0, 1, "second sync, nothing pushed")

	pushNewBranch(t, remote, "feature")

	step(1, 1, 1, "sync after a push")
	step(1, 1, 2, "sync after that")
}

func TestSyncStats_describe(t *testing.T) {

	var s syncStats
	s.cloned.Store(1)
	s.updated.Store(2)
	s.unchanged.Store(4)

	if got, want := s.describe(), "1 cloned · 2 updated · 4 unchanged"; got != want {
		t.Errorf("describe() = %q, want %q", got, want)
	}

	s.recovered.Store(1)
	if got, want := s.describe(), "1 cloned · 2 updated · 4 unchanged · 1 recovered from corruption"; got != want {
		t.Errorf("describe() = %q, want %q", got, want)
	}

	s.reset()
	if got, want := s.describe(), "0 cloned · 0 updated · 0 unchanged"; got != want {
		t.Errorf("after reset describe() = %q, want %q", got, want)
	}
}
