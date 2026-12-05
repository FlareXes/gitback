package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

// Every command's log must begin with run.started naming the command and
// the build, even when the command then fails: this one has no inventory,
// so sync errors out at once.
func TestWorkflow_logsRunStartedWithCommandAndVersion(t *testing.T) {
	stubLogin(t, "alice", nil)

	home := filepath.Join(t.TempDir(), "gb")

	if _, err := Init(context.Background(), InitOptions{
		Home: home, SaveToken: true, Token: fixedToken("ghp_x"),
	}, nil); err != nil {
		t.Fatalf("Init: %v", err)
	}

	a, err := Open(home, nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := a.Sync(context.Background()); err == nil {
		t.Fatal("expected sync to fail without an inventory")
	}
	a.Close()

	paths, _ := store.Resolve(home)
	files, _ := filepath.Glob(filepath.Join(paths.LogDir, "*"))

	var log strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err == nil {
			log.Write(data)
		}
	}

	var started string
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, `"event":"run.started"`) {
			started = line
		}
	}

	if started == "" {
		t.Fatalf("no run.started entry in the log:\n%s", log.String())
	}
	if !strings.Contains(started, `"command":"sync"`) || !strings.Contains(started, `"version":`) {
		t.Errorf("run.started lacks the command or version: %s", started)
	}
}
