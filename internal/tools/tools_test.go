package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestPath_firstAllowedDirectoryWins(t *testing.T) {

	first, second := t.TempDir(), t.TempDir()
	want := write(t, first, "git", 0o755)
	write(t, second, "git", 0o755)
	defer SetDirs(first, second)()

	if got := Path("git"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestPath_laterDirectoryIsUsedWhenEarlierHasNone(t *testing.T) {

	first, second := t.TempDir(), t.TempDir()
	want := write(t, second, "tar", 0o755)
	defer SetDirs(first, second)()

	if got := Path("tar"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

// PATH must have no say, even when it holds the program.
func TestPath_ignoresPATH(t *testing.T) {

	onPath, allowed := t.TempDir(), t.TempDir()
	write(t, onPath, "zstd", 0o755)
	t.Setenv("PATH", onPath)
	defer SetDirs(allowed)()

	if path, ok := Lookup("zstd"); ok {
		t.Errorf("Lookup found %q although it is not in an allowed directory", path)
	}
}

// A missing program still gets an absolute path, so exec fails instead of
// searching PATH.
func TestPath_missingProgramIsStillAbsolute(t *testing.T) {

	dir := t.TempDir()
	defer SetDirs(dir)()

	if got, want := Path("git"), filepath.Join(dir, "git"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestLookup_needsRegularExecutableFile(t *testing.T) {

	dir := t.TempDir()
	write(t, dir, "notexec", 0o644)
	if err := os.Mkdir(filepath.Join(dir, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "linked")
	if err := os.Symlink(write(t, dir, "real", 0o755), link); err != nil {
		t.Fatal(err)
	}
	defer SetDirs(dir)()

	for _, name := range []string{"notexec", "adir", "absent"} {
		if _, ok := Lookup(name); ok {
			t.Errorf("Lookup(%q) succeeded", name)
		}
	}
	if _, ok := Lookup("linked"); !ok {
		t.Error("a symlink to an executable file was rejected")
	}
}
