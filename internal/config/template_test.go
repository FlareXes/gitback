package config

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

var assignment = regexp.MustCompile(`^([a-z_]+) = `)

// writtenConfig renders the template for a fresh installation.
func writtenConfig(t *testing.T) string {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := Write(paths.ConfigFile, Default(paths)); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// Every setting in the written file is explained: the comment block directly
// above it says what it does, which values it takes and what the default is.
// A setting added without a comment fails here.
func TestWrittenConfig_everySettingIsExplained(t *testing.T) {

	lines := strings.Split(writtenConfig(t), "\n")
	seen := 0

	for i, line := range lines {

		m := assignment.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++

		var block []string
		for j := i - 1; j >= 0 && strings.HasPrefix(lines[j], "#"); j-- {
			block = append(block, lines[j])
		}
		text := strings.Join(block, "\n")

		if len(block) < 3 {
			t.Errorf("%s: needs a comment block (what it does, Values:, Default:)", m[1])
		}
		if !strings.Contains(text, "# Values:") {
			t.Errorf("%s: comment has no \"Values:\" line", m[1])
		}
		if !strings.Contains(text, "# Default:") {
			t.Errorf("%s: comment has no \"Default:\" line", m[1])
		}
	}

	if seen == 0 {
		t.Fatal("no settings found in the written config")
	}
}

// The written file lists exactly the settings Config has: none missing, none
// the loader would reject.
func TestWrittenConfig_listsEveryConfigSetting(t *testing.T) {

	got := map[string]bool{}
	section := ""
	for _, line := range strings.Split(writtenConfig(t), "\n") {
		if strings.HasPrefix(line, "[") {
			section = strings.Trim(line, "[]")
			continue
		}
		if m := assignment.FindStringSubmatch(line); m != nil {
			got[section+"."+m[1]] = true
		}
	}

	want := map[string]bool{}
	ct := reflect.TypeOf(Config{})
	for i := 0; i < ct.NumField(); i++ {
		table := strings.ToLower(ct.Field(i).Name)
		st := ct.Field(i).Type
		for j := 0; j < st.NumField(); j++ {
			want[table+"."+st.Field(j).Tag.Get("mapstructure")] = true
		}
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("written settings differ from Config\n got: %v\nwant: %v", got, want)
	}
}

// The default shown in each comment is the real default, not a copy that can
// go stale.
func TestWrittenConfig_commentsShowTheRealDefaults(t *testing.T) {

	text := writtenConfig(t)

	for _, want := range []string{
		"# Default: true\nbackup_gists",
		`# Default: ["owner"]` + "\naffiliation",
		"# Default: 0\nkeep_last",
		"# Default: 3\nworkers",
		"# Default: 3\nretry_attempts",
		"# Default: 20\nminimum_free_disk_percent",
		"# Default: 48\nmax_sync_age_hours",
		"# Default: 48\nmax_snapshot_age_hours",
		"# Default: 30\ndelete_after_days",
		"# Default: 10\nkeep_newest_files",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("written config should contain %q", want)
		}
	}
}

// Values the user chose are written as chosen, with the default still shown.
func TestWrite_keepsChosenValuesAndShowsDefault(t *testing.T) {

	paths := store.NewWithRoot(t.TempDir())
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	cfg := Default(paths)
	cfg.Sync.Workers = 8
	cfg.Snapshot.KeepLast = 7

	if err := Write(paths.ConfigFile, cfg); err != nil {
		t.Fatal(err)
	}

	b, _ := os.ReadFile(paths.ConfigFile)
	text := string(b)

	if !strings.Contains(text, "# Default: 3\nworkers = 8\n") ||
		!strings.Contains(text, "# Default: 0\nkeep_last = 7\n") {
		t.Errorf("chosen values and defaults not both shown:\n%s", text)
	}
}
