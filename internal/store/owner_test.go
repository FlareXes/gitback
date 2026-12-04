package store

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
	if err := ClaimOwner(dir, alice); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, OwnerMarkerName))
	if err != nil || string(b) != alice+"\n" {
		t.Fatalf("marker = %q, %v", b, err)
	}
}

func TestClaim_sameOwnerClaimsAgain(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		if err := ClaimOwner(dir, alice); err != nil {
			t.Fatalf("claim %d: %v", i, err)
		}
	}
}

func TestClaim_differentOwnerIsRefusedAndMarkerKept(t *testing.T) {
	dir := t.TempDir()
	if err := ClaimOwner(dir, alice); err != nil {
		t.Fatal(err)
	}

	err := ClaimOwner(dir, bob)
	var conflict *OwnerConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("err = %v, want *OwnerConflictError", err)
	}
	if conflict.Owner != alice || conflict.Self != bob || conflict.Dir != dir {
		t.Fatalf("conflict = %+v", conflict)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, OwnerMarkerName)); string(b) != alice+"\n" {
		t.Fatalf("refused claim changed the marker: %q", b)
	}
}

func TestClaim_ownerPathIsCleaned(t *testing.T) {
	dir := t.TempDir()
	if err := ClaimOwner(dir, "/srv/alice//x/../config.toml"); err != nil {
		t.Fatal(err)
	}
	if err := ClaimOwner(dir, alice); err != nil {
		t.Fatalf("equivalent path refused: %v", err)
	}
}

func TestClaim_emptyMarkerIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, OwnerMarkerName), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var conflict *OwnerConflictError
	if err := ClaimOwner(dir, alice); !errors.As(err, &conflict) || conflict.Owner != "" {
		t.Fatalf("err = %v, want empty-marker *OwnerConflictError", err)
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
			errs[i] = ClaimOwner(dir, o)
		}()
	}
	wg.Wait()

	wins := 0
	for _, err := range errs {
		var c *OwnerConflictError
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
	if err := CheckOwner(dir, alice); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, OwnerMarkerName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckOwner created a marker (stat err: %v)", err)
	}
	if err := CheckOwner(filepath.Join(dir, "missing"), alice); err != nil {
		t.Fatalf("missing directory: %v", err)
	}

	_ = ClaimOwner(dir, alice)
	var c *OwnerConflictError
	if err := CheckOwner(dir, bob); !errors.As(err, &c) {
		t.Fatalf("CheckOwner(bob) = %v, want conflict", err)
	}
}
