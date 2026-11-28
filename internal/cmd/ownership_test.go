// internal/cmd/ownership_test.go

package cmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/ownership"
	"github.com/flarexes/gitback/internal/runtime"
)

// instance builds a Runtime for one root whose storage is the given
// shared directories, the way two misconfigured instances would be.
func instance(t *testing.T, mirrors, snapshots string) *Runtime {
	t.Helper()
	layout := runtime.NewWithRoot(t.TempDir())
	if err := layout.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default(layout)
	cfg.Storage.MirrorRoot = mirrors
	cfg.Snapshot.OutputDirectory = snapshots

	logger, err := logging.New(layout.LogDir, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logger.Close() })
	return &Runtime{Config: &cfg, Layout: layout, Logger: logger}
}

func TestClaimStorage_secondInstanceIsRefusedBeforeAnyWork(t *testing.T) {
	mirrors, snaps := t.TempDir(), t.TempDir()
	first := instance(t, mirrors, snaps)
	second := instance(t, mirrors, snaps)

	if err := first.claimStorage(); err != nil {
		t.Fatal(err)
	}

	for name, run := range map[string]func() error{
		"claimStorage": second.claimStorage,
		"sync":         func() error { return executeSync(context.Background(), second) },
		"snapshot":     func() error { return executeSnapshot(context.Background(), second, true) },
	} {
		err := run()
		if err == nil || !strings.Contains(err.Error(), first.Layout.ConfigFile) {
			t.Errorf("%s: err = %v, want a refusal naming %s", name, err, first.Layout.ConfigFile)
		}
	}

	// Refused means untouched: only the marker exists in each directory.
	for _, dir := range []string{mirrors, snaps} {
		entries, _ := os.ReadDir(dir)
		if len(entries) != 1 || entries[0].Name() != ownership.MarkerName {
			t.Errorf("%s contains %v, want only the marker", dir, entries)
		}
	}

	log, _ := os.ReadFile(logging.CurrentLogFilePath(second.Layout.LogDir))
	for _, want := range []string{"filesystem.ownership_conflict", `"cause":"config_invalid"`} {
		if !strings.Contains(string(log), want) {
			t.Errorf("log lacks %s:\n%s", want, log)
		}
	}
}

func TestClaimStorage_sameInstanceRunsRepeatedly(t *testing.T) {
	rt := instance(t, filepath.Join(t.TempDir(), "m"), filepath.Join(t.TempDir(), "s"))
	for _, dir := range []string{rt.Config.Storage.MirrorRoot, rt.Config.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := rt.claimStorage(); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
}
