package health

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// TestPopulateSyncStatus_cancelledCause_notCountedAsFailed is a regression
// test for a real incident: Ctrl+C during sync left several repos with
// LastSuccess=false, and health.Generate reported an alarming
// "warning" status even though nothing was actually broken — those
// repos just needed a normal re-sync.
func TestPopulateSyncStatus_cancelledCause_notCountedAsFailed(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	if err := os.MkdirAll(paths.StateDir, 0700); err != nil {
		t.Fatalf("setup: %v", err)
	}

	now := time.Now()

	if err := store.SaveMirrors(
		paths.MirrorsStateFile,
		now, now,
		[]domain.Outcome{
			{Key: "owner/genuinely-broken", LastSuccess: false, Error: "authentication failed"},
			{Key: "owner/interrupted-one", LastSuccess: false, Cause: domain.CauseCancelled, Error: "context canceled"},
			{Key: "owner/interrupted-two", LastSuccess: false, Cause: domain.CauseCancelled, Error: "context canceled"},
			{Key: "owner/healthy", LastSuccess: true},
		},
		nil,
	); err != nil {
		t.Fatalf("setup: %v", err)
	}

	report := &HealthReport{}
	populateSyncStatus(&cfg, paths, report)

	if report.Repositories.Failed != 1 {
		t.Errorf("Failed = %d, want 1 (only the genuine failure)", report.Repositories.Failed)
	}
	if report.Repositories.Interrupted != 2 {
		t.Errorf("Interrupted = %d, want 2", report.Repositories.Interrupted)
	}
	if report.Repositories.Healthy != 1 {
		t.Errorf("Healthy = %d, want 1", report.Repositories.Healthy)
	}
}

// TestUpdateStatus_onlyInterrupted_staysHealthy confirms interrupted-only
// results never trigger the "warning" status — only genuine failures
// should.
func TestUpdateStatus_onlyInterrupted_staysHealthy(t *testing.T) {

	cfg := config.Default(store.NewWithRoot(t.TempDir()))

	report := &HealthReport{
		Repositories: KindHealth{Total: 2, Interrupted: 2},
	}

	updateStatus(&cfg, report)

	if report.Status != "healthy" {
		t.Errorf("Status = %q, want %q", report.Status, "healthy")
	}
}

// A fresh install, a never-completed sync and a state file with zero
// mirrors all mean the same thing: nothing is backed up. None of them may
// read as "healthy" just because zero of zero mirrors failed.
func TestGenerate_noMirrorsIsAWarning(t *testing.T) {

	cases := map[string]func(t *testing.T, paths store.Paths){
		"no state file": func(t *testing.T, paths store.Paths) {},
		"empty state file": func(t *testing.T, paths store.Paths) {
			now := time.Now()
			if err := store.SaveMirrors(paths.MirrorsStateFile, now, now, nil, nil); err != nil {
				t.Fatal(err)
			}
		},
	}

	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {

			paths := store.NewWithRoot(t.TempDir())
			cfg := config.Default(paths)

			// Keep the result independent of how full the machine
			// running the test happens to be.
			cfg.Health.MinimumFreeDiskPercent = 0

			if err := os.MkdirAll(paths.StateDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cfg.Storage.MirrorRoot, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cfg.Snapshot.OutputDirectory, 0700); err != nil {
				t.Fatal(err)
			}
			setup(t, paths)

			report, err := Generate(&cfg, paths)
			if err != nil {
				t.Fatal(err)
			}

			if report.Status != "warning" {
				t.Errorf("Status = %q, want warning", report.Status)
			}
			if !containsText(report.Recommendations, "gitback discover") {
				t.Errorf("recommendations = %v, want advice to run discover and sync", report.Recommendations)
			}
			if containsText(report.Recommendations, "creating a snapshot") {
				t.Errorf("recommendations = %v: a snapshot of nothing should not be suggested", report.Recommendations)
			}
		})
	}
}

func TestUpdateStatus_withMirrors_isNotAffectedByTheNoMirrorsRule(t *testing.T) {

	cfg := config.Default(store.NewWithRoot(t.TempDir()))
	report := &HealthReport{Repositories: KindHealth{Total: 1, Healthy: 1}}

	updateStatus(&cfg, report)

	if report.Status != "healthy" {
		t.Errorf("Status = %q, want healthy", report.Status)
	}
}

func containsText(list []string, want string) bool {
	for _, s := range list {
		if strings.Contains(s, want) {
			return true
		}
	}
	return false
}
