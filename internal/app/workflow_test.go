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

// With no GitHub token, sync must say so at once, as discover does, instead
// of getting as far as the inventory (this instance has none) or trying
// every repository and failing each one. The failure is also logged, so the
// sync.started entry has its sync.failed.
func TestSync_noToken_failsBeforeAnyWork(t *testing.T) {
	t.Setenv("GITBACK_TOKEN", "")

	a := instance(t, t.TempDir(), t.TempDir())

	err := a.sync(context.Background())
	if err == nil {
		t.Fatal("sync succeeded without a token")
	}
	if !strings.Contains(err.Error(), "github token not configured") {
		t.Errorf("error = %q, want it to say the token is not configured", err)
	}

	a.Close()

	files, _ := filepath.Glob(filepath.Join(a.Paths.LogDir, "*"))
	var log strings.Builder
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			log.Write(data)
		}
	}
	if !strings.Contains(log.String(), `"event":"sync.failed"`) {
		t.Errorf("no sync.failed entry in the log:\n%s", log.String())
	}
}

// A discovery that cannot even start (no token) is logged as failed, so the
// discovery_started entry has its pair, as it does for every other failure.
func TestDiscover_noToken_isLoggedAsFailed(t *testing.T) {
	t.Setenv("GITBACK_TOKEN", "")

	a := instance(t, t.TempDir(), t.TempDir())

	err := a.discover(context.Background())
	if err == nil {
		t.Fatal("discover succeeded without a token")
	}
	if !strings.Contains(err.Error(), "github token not configured") {
		t.Errorf("error = %q, want it to say the token is not configured", err)
	}

	a.Close()

	files, _ := filepath.Glob(filepath.Join(a.Paths.LogDir, "*"))
	var log strings.Builder
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			log.Write(data)
		}
	}
	for _, event := range []string{"github.discovery_started", "github.discovery_failed"} {
		if !strings.Contains(log.String(), `"event":"`+event+`"`) {
			t.Errorf("no %s entry in the log:\n%s", event, log.String())
		}
	}
}
