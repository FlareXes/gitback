package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
	"github.com/flarexes/gitback/internal/tools"
)

// TestCheckTokenAvailable_envSet_succeedsWithoutFile guards against a
// false-positive doctor failure for an env-var-only setup — gitback
// init --use-env-token never creates a token file at all, and that's
// correct, not broken.
func TestCheckTokenAvailable_envSet_succeedsWithoutFile(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	t.Setenv("GITBACK_TOKEN", "env-token")

	check := checkTokenAvailable(paths.TokenFile)

	if !check.Success {
		t.Errorf("expected success when GITBACK_TOKEN is set, got failure: %s", check.Message)
	}
}

// TestCheckTokenAvailable_neitherPresent_fails confirms doctor still
// correctly flags a genuinely unconfigured installation.
func TestCheckTokenAvailable_neitherPresent_fails(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	t.Setenv("GITBACK_TOKEN", "")

	check := checkTokenAvailable(paths.TokenFile)

	if check.Success {
		t.Error("expected failure when neither GITBACK_TOKEN nor a token file is present")
	}
}

// TestCheckOwnership_reportsForeignOwnerWithoutClaiming: doctor flags a
// directory another instance owns and never creates a marker itself.
func TestCheckOwnership_reportsForeignOwnerWithoutClaiming(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	dir := t.TempDir()

	if c := checkOwnership("mirror ownership", dir, paths); !c.Success {
		t.Fatalf("unowned directory flagged: %s", c.Message)
	}
	if _, err := os.Stat(filepath.Join(dir, store.OwnerMarkerName)); err == nil {
		t.Fatal("doctor created a marker")
	}

	if err := store.ClaimOwner(dir, "/srv/other/config.toml"); err != nil {
		t.Fatal(err)
	}
	c := checkOwnership("mirror ownership", dir, paths)
	if c.Success || !strings.Contains(c.Message, "/srv/other/config.toml") || c.Recommendation == "" {
		t.Fatalf("foreign owner not reported usefully: %+v", c)
	}

	if err := os.WriteFile(filepath.Join(dir, store.OwnerMarkerName), []byte(paths.ConfigFile+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if c := checkOwnership("mirror ownership", dir, paths); !c.Success {
		t.Fatalf("own directory flagged: %s", c.Message)
	}
}

// Advice belongs to a failed check. A check that passed must not carry
// "Install Git." into the JSON report of a machine that has git.
func TestCheckExecutable_recommendationOnlyOnFailure(t *testing.T) {

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "fake-tool"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tools.SetDirs(dir))

	if got := checkExecutable("fake-tool", "Install it."); !got.Success || got.Recommendation != "" {
		t.Errorf("passing check = %+v, want success and no recommendation", got)
	}

	got := checkExecutable("gitback-no-such-program", "Install it.")
	if got.Success || got.Recommendation != "Install it." || !strings.Contains(got.Message, dir) {
		t.Errorf("failing check = %+v, want failure with message and recommendation", got)
	}
}
