// internal/ownership/ownership_test.go

package ownership

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

const (
	alice = "/srv/alice/config.toml"
	bob   = "/srv/bob/config.toml"
)

func TestClaim_firstClaimCreatesMarker(t *testing.T) {
	dir := t.TempDir()
	if err := Claim(dir, alice); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, MarkerName))
	if err != nil || string(b) != alice+"\n" {
		t.Fatalf("marker = %q, %v", b, err)
	}
}

func TestClaim_sameOwnerClaimsAgain(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		if err := Claim(dir, alice); err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
	}
}

func TestClaim_differentOwnerIsRefusedAndMarkerKept(t *testing.T) {
	dir := t.TempDir()
	if err := Claim(dir, alice); err != nil {
		t.Fatal(err)
	}

	err := Claim(dir, bob)
	var conflict *ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want *ConflictError", err)
	}
	if conflict.Owner != alice || conflict.Self != bob || conflict.Dir != dir {
		t.Fatalf("conflict = %+v", conflict)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, MarkerName)); string(b) != alice+"\n" {
		t.Fatalf("refused claim changed the marker: %q", b)
	}
}

func TestClaim_ownerPathIsCleaned(t *testing.T) {
	dir := t.TempDir()
	if err := Claim(dir, "/srv/alice//x/../config.toml"); err != nil {
		t.Fatal(err)
	}
	if err := Claim(dir, alice); err != nil {
		t.Fatalf("equivalent path refused: %v", err)
	}
}

func TestClaim_emptyMarkerIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, MarkerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var conflict *ConflictError
	if err := Claim(dir, alice); !errors.As(err, &conflict) || conflict.Owner != "" {
		t.Fatalf("err = %v, want empty-marker *ConflictError", err)
	}
}

func TestClaim_concurrentClaimsExactlyOneWins(t *testing.T) {
	dir := t.TempDir()
	owners := []string{alice, bob, "/srv/carol/config.toml", "/srv/dave/config.toml"}

	errs := make([]error, len(owners))
	var wg sync.WaitGroup
	for i, o := range owners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Claim(dir, o)
		}()
	}
	wg.Wait()

	wins := 0
	for _, err := range errs {
		var c *ConflictError
		switch {
		case err == nil:
			wins++
		case !errors.As(err, &c):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if wins != 1 {
		t.Fatalf("%d instances claimed the directory, want exactly 1", wins)
	}
}

func TestCheck_neverCreatesAMarker(t *testing.T) {
	dir := t.TempDir()
	if err := Check(dir, alice); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, MarkerName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Check created a marker (stat err: %v)", err)
	}
	if err := Check(filepath.Join(dir, "missing"), alice); err != nil {
		t.Fatalf("missing directory: %v", err)
	}

	_ = Claim(dir, alice)
	var c *ConflictError
	if err := Check(dir, bob); !errors.As(err, &c) {
		t.Fatalf("Check(bob) = %v, want conflict", err)
	}
}
