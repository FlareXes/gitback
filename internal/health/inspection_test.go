package health

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// healthyMachine lays out an installation where nothing is wrong: one good
// mirror, a sync and a snapshot from an hour ago, and room on the disk.
func healthyMachine(t *testing.T) (*config.Config, store.Paths, time.Time) {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Health.MinimumFreeDiskPercent = 0 // independent of the test machine's disk

	for _, dir := range []string{paths.StateDir, cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
	hourAgo := now.Add(-time.Hour)

	err := store.SaveMirrors(paths.MirrorsStateFile, hourAgo, hourAgo,
		[]domain.Outcome{{Key: "owner/repo", LastSuccess: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}

	snapshot := filepath.Join(cfg.Snapshot.OutputDirectory, domain.FileStamp(hourAgo)+".tar.zst")
	if err := os.WriteFile(snapshot, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}

	return &cfg, paths, now
}

func TestGenerate_healthyMachineIsHealthy(t *testing.T) {

	cfg, paths, now := healthyMachine(t)

	// A person who keeps one snapshot chose to; that is not a warning.
	cfg.Snapshot.KeepLast = 1

	report, err := generate(cfg, paths, now)
	if err != nil {
		t.Fatal(err)
	}

	if report.Status != "healthy" || len(report.Warnings) != 0 {
		t.Errorf("status = %q, warnings = %v; want healthy and none", report.Status, report.Warnings)
	}
}

// When health cannot look at part of the backup it must not say "healthy".
// The exit status is what a scheduler alerts on, and it used to stay 0
// exactly when health was blind.
func TestGenerate_somethingHealthCouldNotInspectIsAWarning(t *testing.T) {

	cases := map[string]struct {
		break_ func(t *testing.T, cfg *config.Config, paths store.Paths)
		want   string
	}{
		"snapshot directory cannot be read": {
			break_: func(t *testing.T, cfg *config.Config, _ store.Paths) {
				// A file where the directory should be: ReadDir fails, statfs does not.
				if err := os.RemoveAll(cfg.Snapshot.OutputDirectory); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(cfg.Snapshot.OutputDirectory, []byte("x"), 0600); err != nil {
					t.Fatal(err)
				}
			},
			want: "could not read snapshot directory",
		},
		"disk usage cannot be read": {
			break_: func(t *testing.T, cfg *config.Config, _ store.Paths) {
				if err := os.RemoveAll(cfg.Storage.MirrorRoot); err != nil {
					t.Fatal(err)
				}
			},
			want: "could not read disk usage",
		},
		"time of the last sync is unreadable": {
			break_: func(t *testing.T, _ *config.Config, paths store.Paths) {
				state := `{"sync_completed_at":"yesterday","repositories":[{"name":"owner/repo","last_success":true}],"gists":[]}`
				if err := os.WriteFile(paths.MirrorsStateFile, []byte(state), 0600); err != nil {
					t.Fatal(err)
				}
			},
			want: "could not read the time of the last sync",
		},
		"mirror state file is unreadable": {
			break_: func(t *testing.T, _ *config.Config, paths store.Paths) {
				if err := os.WriteFile(paths.MirrorsStateFile, []byte("not json"), 0600); err != nil {
					t.Fatal(err)
				}
			},
			want: "mirror state file is unreadable",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {

			cfg, paths, now := healthyMachine(t)
			tc.break_(t, cfg, paths)

			report, err := generate(cfg, paths, now)
			if err != nil {
				t.Fatal(err)
			}

			if !containsText(report.Warnings, tc.want) {
				t.Fatalf("warnings = %v, want one containing %q", report.Warnings, tc.want)
			}
			if report.Status == "healthy" {
				t.Errorf("Status = healthy although health could not inspect it (%s)", tc.want)
			}
		})
	}
}
