package snapshot

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/filesystem"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/runtime"
	"github.com/flarexes/gitback/internal/state"
)

// A snapshot that dies partway (here: zstd hits a full disk after writing
// part of its output) must leave no .tar, .zst or .sha256 behind, and
// must be reported as disk full.
func TestCreate_failedSnapshotLeavesNothingBehind(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	layout := runtime.NewWithRoot(t.TempDir())
	cfg := config.Default(layout)

	for _, dir := range []string{
		layout.StateDir, layout.LogDir,
		cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := state.SaveMirrors(layout.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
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

	logger, err := logging.New(layout.LogDir, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	err = New(&cfg, layout, logger).Create(context.Background(), false)

	if !filesystem.IsDiskFull(err) {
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
