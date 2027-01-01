package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

func TestValidate_storagePaths(t *testing.T) {

	tests := []struct {
		name      string
		mutate    func(c *Config)
		wantIssue string // "" means the config must be valid
	}{
		{
			name:   "defaults are valid",
			mutate: func(c *Config) {},
		},
		{
			name:      "negative git timeout",
			mutate:    func(c *Config) { c.Sync.GitTimeoutMinutes = -1 },
			wantIssue: "sync.git_timeout_minutes must be >= 0",
		},
		{
			name:   "owner and collaborator",
			mutate: func(c *Config) { c.GitHub.Affiliation = []string{"owner", "collaborator"} },
		},
		{
			name:      "empty affiliation",
			mutate:    func(c *Config) { c.GitHub.Affiliation = nil },
			wantIssue: "github.affiliation must list at least one of",
		},
		{
			name:      "unknown affiliation",
			mutate:    func(c *Config) { c.GitHub.Affiliation = []string{"owner", "everything"} },
			wantIssue: `unknown value "everything"`,
		},
		{
			name:      "duplicate affiliation",
			mutate:    func(c *Config) { c.GitHub.Affiliation = []string{"owner", "owner"} },
			wantIssue: `lists "owner" twice`,
		},
		{
			name:      "negative max sync age",
			mutate:    func(c *Config) { c.Health.MaxSyncAgeHours = -1 },
			wantIssue: "health.max_sync_age_hours must be >= 0",
		},
		{
			name:      "negative max snapshot age",
			mutate:    func(c *Config) { c.Health.MaxSnapshotAgeHours = -1 },
			wantIssue: "health.max_snapshot_age_hours must be >= 0",
		},
		{
			name: "max age zero turns the checks off",
			mutate: func(c *Config) {
				c.Health.MaxSyncAgeHours = 0
				c.Health.MaxSnapshotAgeHours = 0
			},
		},
		{
			name:      "negative keep_last",
			mutate:    func(c *Config) { c.Snapshot.KeepLast = -1 },
			wantIssue: "snapshot.keep_last must be >= 0",
		},
		{
			name:      "negative delete_after_days",
			mutate:    func(c *Config) { c.Logging.DeleteAfterDays = -1 },
			wantIssue: "logging.delete_after_days must be >= 0",
		},
		{
			name:      "negative keep_newest_files",
			mutate:    func(c *Config) { c.Logging.KeepNewestFiles = -1 },
			wantIssue: "logging.keep_newest_files must be >= 0",
		},
		{
			name:      "relative mirror_root",
			mutate:    func(c *Config) { c.Storage.MirrorRoot = "mirrors" },
			wantIssue: "storage.mirror_root must be an absolute path",
		},
		{
			name:      "tilde is not expanded",
			mutate:    func(c *Config) { c.Storage.MirrorRoot = "~/mirrors" },
			wantIssue: "~ is not expanded",
		},
		{
			name:      "relative snapshot directory",
			mutate:    func(c *Config) { c.Snapshot.OutputDirectory = "snapshots" },
			wantIssue: "snapshot.output_directory must be an absolute path",
		},
		{
			name:      "mirror_root is the filesystem root",
			mutate:    func(c *Config) { c.Storage.MirrorRoot = "/" },
			wantIssue: "storage.mirror_root must not be the filesystem root",
		},
		{
			name:      "mirror_root could be read as an option",
			mutate:    func(c *Config) { c.Storage.MirrorRoot = "/data/-mirrors" },
			wantIssue: "storage.mirror_root must not be a directory whose name starts with",
		},
		{
			name:      "same directory",
			mutate:    func(c *Config) { c.Snapshot.OutputDirectory = c.Storage.MirrorRoot },
			wantIssue: "must be different directories",
		},
		{
			name: "same directory written differently",
			mutate: func(c *Config) {
				c.Snapshot.OutputDirectory = c.Storage.MirrorRoot + "/./"
			},
			wantIssue: "must be different directories",
		},
		{
			name: "snapshot directory inside mirror_root",
			mutate: func(c *Config) {
				c.Snapshot.OutputDirectory = filepath.Join(c.Storage.MirrorRoot, "snapshots")
			},
			wantIssue: "must not be inside storage.mirror_root",
		},
		{
			name: "mirror_root inside snapshot directory",
			mutate: func(c *Config) {
				c.Storage.MirrorRoot = filepath.Join(c.Snapshot.OutputDirectory, "mirrors")
			},
			wantIssue: "must not be inside snapshot.output_directory",
		},
		{
			// A shared name prefix is not nesting.
			name: "siblings with a common name prefix are fine",
			mutate: func(c *Config) {
				c.Storage.MirrorRoot = "/data/mirrors"
				c.Snapshot.OutputDirectory = "/data/mirrors-snapshots"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			cfg := Default(store.NewWithRoot(t.TempDir()))
			tt.mutate(&cfg)

			err := cfg.Validate()

			if tt.wantIssue == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want valid", err)
				}
				return
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantIssue) {
				t.Fatalf("Validate() error = %v, want it to contain %q", err, tt.wantIssue)
			}
		})
	}
}

// Load must normalise configured paths so every consumer sees one
// spelling of each directory.
func TestLoad_cleansConfiguredPaths(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()

	cfg := Default(paths)
	cfg.Storage.MirrorRoot = root + "/mirrors/"
	cfg.Snapshot.OutputDirectory = root + "/x/../snapshots"

	if err := Write(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	got, err := Load(paths)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if want := filepath.Join(root, "mirrors"); got.Storage.MirrorRoot != want {
		t.Errorf("MirrorRoot = %q, want %q", got.Storage.MirrorRoot, want)
	}
	if want := filepath.Join(root, "snapshots"); got.Snapshot.OutputDirectory != want {
		t.Errorf("OutputDirectory = %q, want %q", got.Snapshot.OutputDirectory, want)
	}
}

// Equal paths are not "inside": storage.mirror_root equal to the snapshot
// directory is reported by its own message, before this is asked.
func TestStrictlyInside(t *testing.T) {
	for _, tt := range []struct {
		child, parent string
		want          bool
	}{
		{"/data/a", "/data/a", false},
		{"/data/a/b", "/data/a", true},
		{"/data/a", "/data/a/b", false},
		{"/data/mirrors-snapshots", "/data/mirrors", false}, // a string prefix is not a parent
		{"/other", "/data/a", false},
	} {
		if got := strictlyInside(tt.child, tt.parent); got != tt.want {
			t.Errorf("strictlyInside(%q, %q) = %v, want %v", tt.child, tt.parent, got, tt.want)
		}
	}
}
