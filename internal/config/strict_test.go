package config

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

// loadText writes text as the config file of a fresh installation and loads it.
func loadText(t *testing.T, text string) (*Config, error) {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	return Load(paths)
}

func TestLoad_unknownSettingsAreRejected(t *testing.T) {

	tests := []struct {
		name string
		text string
		want string // a word the message must mention
	}{
		{"misspelt key", "[sync]\nretry_atempts = 5\n", "retry_atempts"},
		{"key under the wrong table", "[storage]\nprune = true\n", "prune"},
		{"unknown table", "[snapshots]\nretention = 3\n", "snapshots"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadText(t, tt.text)
			if err == nil {
				t.Fatal("an unrecognised setting must be an error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("the error should name %q, got: %v", tt.want, err)
			}
			if !strings.Contains(err.Error(), "does not recognise") {
				t.Fatalf("the error should say what is wrong, got: %v", err)
			}
		})
	}
}

// What `gitback init` writes must load under the strict rules.
func TestWrite_outputLoadsStrictly(t *testing.T) {
	paths := store.NewWithRoot(t.TempDir())
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	want := Default(paths)
	if err := Write(paths.ConfigFile, want); err != nil {
		t.Fatal(err)
	}

	got, err := Load(paths)
	if err != nil {
		t.Fatalf("a freshly written config must load: %v", err)
	}
	if !reflect.DeepEqual(*got, want) {
		t.Errorf("round trip changed the config\n got: %+v\nwant: %+v", *got, want)
	}
}

func TestLoad_affiliationIsAList(t *testing.T) {

	got, err := loadText(t, "[github]\naffiliation = [\"owner\", \"collaborator\"]\n")
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"owner", "collaborator"}
	if !reflect.DeepEqual(got.GitHub.Affiliation, want) {
		t.Errorf("Affiliation = %v, want %v", got.GitHub.Affiliation, want)
	}
}

// A config written by an older gitback has no affiliation. It must load
// with the default, which is the owner only.
func TestLoad_missingAffiliationDefaultsToOwner(t *testing.T) {

	got, err := loadText(t, "[github]\nbackup_gists = false\n")
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(got.GitHub.Affiliation, []string{"owner"}) {
		t.Errorf("Affiliation = %v, want [owner]", got.GitHub.Affiliation)
	}
}

func TestLoad_partialConfigKeepsDefaultsForTheRest(t *testing.T) {
	got, err := loadText(t, "[sync]\nworkers = 7\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.Sync.Workers != 7 || got.Sync.RetryAttempts != Default(store.NewWithRoot(t.TempDir())).Sync.RetryAttempts {
		t.Errorf("sync = %+v", got.Sync)
	}
}

// A setting that was renamed gets a message that says what replaced it, and
// every renamed setting in the file is named at once.
func TestLoad_renamedSettingsSayWhatReplacedThem(t *testing.T) {

	text := "[snapshot]\nretention = 3\n[health]\nmax_age_hours = 24\n[logging]\nretention_days = 7\nmin_keep = 2\n"

	_, err := loadText(t, text)
	if err == nil {
		t.Fatal("renamed settings must be an error")
	}

	for _, want := range []string{
		"snapshot.retention  ->  snapshot.keep_last",
		"health.max_age_hours  ->  health.max_sync_age_hours and health.max_snapshot_age_hours",
		"logging.retention_days  ->  logging.delete_after_days",
		"logging.min_keep  ->  logging.keep_newest_files",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should contain %q, got: %v", want, err)
		}
	}
}

// The new names load.
func TestLoad_newSettingNames(t *testing.T) {

	text := "[snapshot]\nkeep_last = 3\n[health]\nmax_sync_age_hours = 24\nmax_snapshot_age_hours = 192\n" +
		"[logging]\ndelete_after_days = 7\nkeep_newest_files = 2\n"

	got, err := loadText(t, text)
	if err != nil {
		t.Fatal(err)
	}

	if got.Snapshot.KeepLast != 3 || got.Health.MaxSyncAgeHours != 24 ||
		got.Health.MaxSnapshotAgeHours != 192 ||
		got.Logging.DeleteAfterDays != 7 || got.Logging.KeepNewestFiles != 2 {
		t.Errorf("settings not read: %+v", *got)
	}
}

// Settings come from config.toml only. The environment must not override
// them, under any spelling of the name.
func TestLoad_environmentDoesNotOverrideSettings(t *testing.T) {
	for _, name := range []string{"SYNC.WORKERS", "SYNC_WORKERS", "sync.workers", "GITBACK_SYNC_WORKERS"} {
		t.Setenv(name, "9")
	}

	got, err := loadText(t, "[sync]\nworkers = 3\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.Sync.Workers != 3 {
		t.Errorf("sync.workers = %d, want 3 from the file", got.Sync.Workers)
	}
}
