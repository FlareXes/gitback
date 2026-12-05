package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

// The example file is documentation people copy into place, so it must
// load as-is and must describe the real defaults. If a default changes
// and the example does not, this fails.
func TestExampleLoadsAndMatchesDefaults(t *testing.T) {
	data := t.TempDir()
	paths := store.NewWithRoot(t.TempDir())
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	// The example shows a placeholder home; point it at a real directory.
	text := strings.ReplaceAll(Example, "/home/user/.local/share/gitback", data)
	if err := os.WriteFile(paths.ConfigFile, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := Load(paths)
	if err != nil {
		t.Fatalf("example config does not load: %v", err)
	}

	want := Default(paths)
	want.Storage.MirrorRoot = filepath.Join(data, "mirrors")
	want.Snapshot.OutputDirectory = filepath.Join(data, "snapshots")
	// The one deliberate difference: the example suggests keeping 7
	// snapshots and says so, while the default keeps all of them.
	want.Snapshot.Retention = 7

	if !reflect.DeepEqual(*got, want) {
		t.Errorf("example differs from defaults\n got: %+v\nwant: %+v", *got, want)
	}
}
