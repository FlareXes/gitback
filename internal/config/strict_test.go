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
