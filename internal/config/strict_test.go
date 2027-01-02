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

// A value of the wrong type must be an error, not converted to something near
// it: keep_last = true would keep one snapshot and delete the rest.
func TestLoad_wrongTypesAreRejected(t *testing.T) {

	// Every setting, each with values of the other types.
	settings := map[string]struct {
		wrong []string
		want  string
	}{
		"whole number": {[]string{`true`, `2.9`, `2.0`, `"5"`, `""`, `[3]`, `2026-01-01`, `nan`}, "must be a whole number"},
		"switch":       {[]string{`1`, `0`, `0.5`, `"true"`, `""`, `[true]`}, "must be true or false"},
		"text":         {[]string{`5`, `true`, `1.5`, `["/a"]`}, "must be text"},
		"list":         {[]string{`"owner"`, `5`, `true`}, "must be a list"},
	}

	kinds := map[reflect.Kind]string{
		reflect.Int: "whole number", reflect.Bool: "switch", reflect.String: "text", reflect.Slice: "list",
	}

	tables := reflect.TypeOf(Config{})
	for i := range tables.NumField() {
		table := tables.Field(i)
		for j := range table.Type.NumField() {
			field := table.Type.Field(j)
			key := field.Tag.Get("mapstructure")

			setting, ok := settings[kinds[field.Type.Kind()]]
			if !ok {
				t.Fatalf("%s is a %s; checkType does not check those", key, field.Type)
			}
			for _, value := range setting.wrong {
				text := "[" + strings.ToLower(table.Name) + "]\n" + key + " = " + value + "\n"
				_, err := loadText(t, text)
				if err == nil || !strings.Contains(err.Error(), key+"' "+setting.want) {
					t.Errorf("%q: err = %v, want it to say %q", text, err, setting.want)
				}
			}
		}
	}

	// Inside a list too.
	if _, err := loadText(t, "[github]\naffiliation = [1]\n"); err == nil {
		t.Error("a number in the affiliation list was accepted")
	}
}

// 300 once became 44, because the setting was kept in a single byte.
func TestLoad_freeDiskPercentOutOfRangeIsRejected(t *testing.T) {
	for _, value := range []string{"-1", "101", "256", "300"} {
		_, err := loadText(t, "[health]\nminimum_free_disk_percent = "+value+"\n")
		if err == nil || !strings.Contains(err.Error(), "must be between 0 and 100") {
			t.Errorf("%s: err = %v", value, err)
		}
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
