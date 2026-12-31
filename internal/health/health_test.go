package health

import (
	"os"
	"path/filepath"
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

// freshnessFixture lays out a machine whose last sync finished at syncedAt
// and whose snapshot directory holds the given files, then returns the
// report for the moment `now`.
func freshnessFixture(t *testing.T, maxAgeHours int, now, syncedAt time.Time, snapshotFiles ...string) *HealthReport {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Health.MinimumFreeDiskPercent = 0 // independent of the test machine's disk
	cfg.Health.MaxSyncAgeHours = maxAgeHours
	cfg.Health.MaxSnapshotAgeHours = maxAgeHours

	for _, dir := range []string{paths.StateDir, cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	err := store.SaveMirrors(paths.MirrorsStateFile, syncedAt, syncedAt,
		[]domain.Outcome{{Key: "owner/repo", LastSuccess: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range snapshotFiles {
		if err := os.WriteFile(filepath.Join(cfg.Snapshot.OutputDirectory, name), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	report, err := generate(&cfg, paths, now)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestFreshness(t *testing.T) {

	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	hoursAgo := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	snap := func(h int) string { return domain.SnapshotName(hoursAgo(h), false) }
	partial := func(h int) string { return domain.SnapshotName(hoursAgo(h), true) }

	t.Run("recent sync and snapshot are healthy", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(5), snap(6))
		if r.Status != "healthy" || r.Sync.Stale || r.Snapshots.Stale {
			t.Errorf("status = %q, sync stale = %v, snapshot stale = %v; want healthy and fresh",
				r.Status, r.Sync.Stale, r.Snapshots.Stale)
		}
	})

	t.Run("old sync warns", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(24*5), snap(6))
		if r.Status != "warning" || !r.Sync.Stale {
			t.Errorf("status = %q, sync stale = %v; want warning and stale", r.Status, r.Sync.Stale)
		}
		if !containsText(r.Warnings, "last sync finished 5 days ago") {
			t.Errorf("warnings = %v", r.Warnings)
		}
	})

	t.Run("old snapshot warns even though the sync is fresh", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(1), snap(24*10), snap(24*9))
		if r.Status != "warning" || !r.Snapshots.Stale || r.Sync.Stale {
			t.Errorf("status = %q, snapshot stale = %v, sync stale = %v", r.Status, r.Snapshots.Stale, r.Sync.Stale)
		}
		if r.Snapshots.LatestComplete != snap(24*9) {
			t.Errorf("LatestComplete = %q, want %q", r.Snapshots.LatestComplete, snap(24*9))
		}
	})

	t.Run("a recent partial snapshot does not make the backup current", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(1), snap(24*10), partial(2))
		if !r.Snapshots.Stale {
			t.Error("a partial snapshot hid a stale complete one")
		}
		if r.Snapshots.Latest != partial(2) {
			t.Errorf("Latest = %q, want the partial one", r.Snapshots.Latest)
		}
	})

	t.Run("only partial snapshots warns", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(1), partial(2))
		if !r.Snapshots.Stale || !containsText(r.Warnings, "no complete snapshot") {
			t.Errorf("stale = %v, warnings = %v", r.Snapshots.Stale, r.Warnings)
		}
	})

	t.Run("a limit of 0 turns the check off", func(t *testing.T) {
		r := freshnessFixture(t, 0, now, hoursAgo(24*400), snap(24*400))
		if r.Status != "healthy" || r.Sync.Stale || r.Snapshots.Stale {
			t.Errorf("status = %q with the check off", r.Status)
		}
	})

	t.Run("the ages are reported, even with the checks off", func(t *testing.T) {
		for _, limit := range []int{48, 0} {
			r := freshnessFixture(t, limit, now, hoursAgo(5), snap(6))

			if r.Sync.AgeSeconds == nil || *r.Sync.AgeSeconds != 5*3600 {
				t.Errorf("limit %d: sync age = %v, want %d seconds", limit, r.Sync.AgeSeconds, 5*3600)
			}
			if r.Snapshots.AgeSeconds == nil || *r.Snapshots.AgeSeconds != 6*3600 {
				t.Errorf("limit %d: snapshot age = %v, want %d seconds", limit, r.Snapshots.AgeSeconds, 6*3600)
			}
		}
	})

	t.Run("a tar.zst that is not ours is not a snapshot", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(1), "my-own-copy.tar.zst")
		if r.Snapshots.Count != 0 || r.Snapshots.AgeSeconds != nil || r.Snapshots.Stale {
			t.Errorf("snapshots = %+v, want none", r.Snapshots)
		}
	})

	// It sorts after every snapshot, so it used to be the "newest" one, and a
	// name without a time is never stale.
	t.Run("a tar.zst that is not ours does not hide a stale snapshot", func(t *testing.T) {
		r := freshnessFixture(t, 48, now, hoursAgo(1), snap(24*10), "photos.tar.zst")
		if r.Status != "warning" || !r.Snapshots.Stale || r.Snapshots.LatestComplete != snap(24*10) {
			t.Errorf("status = %q, snapshots = %+v; want a stale %s", r.Status, r.Snapshots, snap(24*10))
		}
	})
}
