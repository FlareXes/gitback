package snapshot

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

func TestPlanRetention(t *testing.T) {

	tests := []struct {
		name  string
		files []string
		keep  int
		want  []string
	}{
		{
			name:  "keeps newest complete ones",
			files: []string{"2026-01-01T00-00-00Z.tar.zst", "2026-01-02T00-00-00Z.tar.zst", "2026-01-03T00-00-00Z.tar.zst"},
			keep:  2,
			want:  []string{"2026-01-01T00-00-00Z.tar.zst"},
		},
		{
			// The bug this guards: with keep=2, three partial snapshots
			// used to push both good ones out.
			name: "partial snapshots never push complete ones out",
			files: []string{
				"2026-01-01T00-00-00Z.tar.zst",
				"2026-01-02T00-00-00Z.tar.zst",
				"2026-01-03T00-00-00Z.partial.tar.zst",
				"2026-01-04T00-00-00Z.partial.tar.zst",
				"2026-01-05T00-00-00Z.partial.tar.zst",
			},
			keep: 2,
			want: nil,
		},
		{
			name: "a newer complete snapshot supersedes older partial ones",
			files: []string{
				"2026-01-01T00-00-00Z.tar.zst",
				"2026-01-02T00-00-00Z.partial.tar.zst",
				"2026-01-03T00-00-00Z.tar.zst",
				"2026-01-04T00-00-00Z.partial.tar.zst",
			},
			keep: 5,
			want: []string{"2026-01-02T00-00-00Z.partial.tar.zst"},
		},
		{
			name:  "only partial snapshots: keep them all",
			files: []string{"2026-01-01T00-00-00Z.partial.tar.zst", "2026-01-02T00-00-00Z.partial.tar.zst"},
			keep:  1,
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := planRetention(tt.files, tt.keep)
			sort.Strings(got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("planRetention = %v, want %v", got, tt.want)
			}
		})
	}
}

// Retention with nothing to delete must still say it finished, or the log
// shows retention_started with no ending.
func TestApplyRetention_logsCompletionWhenNothingIsDeleted(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Snapshot.KeepLast = 5

	for _, dir := range []string{paths.LogDir, cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	name := "2026-12-05T15-07-07Z.tar.zst"
	if err := os.WriteFile(filepath.Join(cfg.Snapshot.OutputDirectory, name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	logger, err := logging.New(paths.LogDir, paths.Home, 1, 30)
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyRetention(&cfg, logger); err != nil {
		t.Fatal(err)
	}
	logger.Close()

	files, _ := filepath.Glob(filepath.Join(paths.LogDir, "*"))
	var text strings.Builder
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			text.Write(data)
		}
	}

	if !strings.Contains(text.String(), `"event":"snapshot.retention_completed"`) {
		t.Errorf("no retention_completed after a retention pass that deleted nothing:\n%s", text.String())
	}
	if _, err := os.Stat(filepath.Join(cfg.Snapshot.OutputDirectory, name)); err != nil {
		t.Error("the only snapshot was deleted")
	}
}

// A person may keep other archives in the snapshot directory. Retention used
// to delete those that sort before the snapshots, and to count those that sort
// after them, which pushed the real snapshots out.
func TestApplyRetention_leavesOtherArchivesAlone(t *testing.T) {

	cfg := config.Default(store.NewWithRoot(t.TempDir()))
	cfg.Snapshot.KeepLast = 1
	dir := cfg.Snapshot.OutputDirectory

	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	const oldest, newest = "2026-01-01T00-00-00Z.tar.zst", "2026-01-02T00-00-00Z.tar.zst"
	others := []string{
		"0-old-laptop.tar.zst",                        // sorts first
		"2026-01-01T00-00-00Z-before-upgrade.tar.zst", // a snapshot, renamed to keep it
		"photos.partial.tar.zst",
		"photos.tar.zst", // sorts last
	}

	for _, name := range append([]string{oldest, newest}, others...) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := ApplyRetention(&cfg, nil); err != nil {
		t.Fatal(err)
	}

	var got []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		got = append(got, entry.Name())
	}

	want := append([]string{newest}, others...)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("left on disk: %v\nwant:         %v", got, want)
	}
}
