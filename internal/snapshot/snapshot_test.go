package snapshot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// A snapshot that dies partway (here: zstd hits a full disk after writing
// part of its output) must leave no .tar, .zst or .sha256 behind, and
// must be reported as disk full.
func TestCreate_failedSnapshotLeavesNothingBehind(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	for _, dir := range []string{
		paths.StateDir, paths.LogDir,
		cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	// Fake zstd: write a partial output next to the input (the tar file
	// is the LAST argument; earlier ones are flags like -T2), then fail
	// like a full disk.
	shim := t.TempDir()
	script := "#!/bin/sh\nfor f; do :; done\nhead -c 10 \"$f\" > \"$f.zst\"\n" +
		"echo 'zstd: write error : No space left on device' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	logger, err := logging.New(paths.LogDir, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	err = New(&cfg, paths, logger, nil).Create(context.Background(), false)

	if !store.IsDiskFull(err) {
		t.Errorf("Create() error = %v, want a disk-full error", err)
	}

	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("failed snapshot left files behind: %v", names)
	}
}

// A snapshot contains exactly the mirrors and the mirror state. Other
// things that live under mirror_root (quarantined copies, the ownership
// marker) must stay out, and a GitHub owner that happens to be called
// "quarantine" must not be mistaken for the quarantine directory.
func TestCreateTar_archivesOnlyMirrorData(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	for _, withGists := range []bool{true, false} {

		name := "with gists"
		if !withGists {
			name = "without a gists directory"
		}

		t.Run(name, func(t *testing.T) {

			paths := store.NewWithRoot(t.TempDir())
			cfg := config.Default(paths)
			base := filepath.Base(cfg.Storage.MirrorRoot)
			stateFile := filepath.Base(paths.MirrorsStateFile)

			// Written to disk: [path on disk] -> [member name expected in the archive, "" if none]
			files := map[string]string{
				filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "acme", "api.git", "HEAD"):        base + "/repositories/acme/api.git/HEAD",
				filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "quarantine", "tool.git", "HEAD"): base + "/repositories/quarantine/tool.git/HEAD",
				paths.MirrorsStateFile: stateFile,

				filepath.Join(cfg.Mirrors().QuarantineDir(), "repositories", "acme", "broken.git", "HEAD"): "",
				filepath.Join(cfg.Storage.MirrorRoot, ".gitback-owner"):                                    "",
			}
			if withGists {
				files[filepath.Join(cfg.Mirrors().KindDir(domain.KindGist), "abc123.git", "HEAD")] = base + "/gists/abc123.git/HEAD"
			}

			for path := range files {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			out := filepath.Join(t.TempDir(), "snap.tar")

			if err := New(&cfg, paths, nil, nil).createTar(context.Background(), out); err != nil {
				t.Fatalf("createTar() error = %v", err)
			}

			listing, err := exec.Command("tar", "-tf", out).Output()
			if err != nil {
				t.Fatalf("list archive: %v", err)
			}

			got := map[string]bool{}
			for _, line := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
				got[line] = true
			}

			for _, member := range files {
				if member != "" && !got[member] {
					t.Errorf("archive is missing %q", member)
				}
			}

			for member := range got {
				if strings.HasPrefix(member, base+"/quarantine") || strings.HasSuffix(member, ".gitback-owner") {
					t.Errorf("archive must not contain %q", member)
				}
			}
		})
	}
}
