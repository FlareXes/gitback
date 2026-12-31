package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
)

// Open used to create a missing storage directory. With a USB disk taken out,
// that put a new, empty backup on the system disk.
func TestOpen_missingStorageDirectoryIsAnError(t *testing.T) {

	tests := []struct {
		name    string
		dir     func(*config.Config) string
		setting string
	}{
		{"mirrors", func(c *config.Config) string { return c.Storage.MirrorRoot }, "storage.mirror_root"},
		{"snapshots", func(c *config.Config) string { return c.Snapshot.OutputDirectory }, "snapshot.output_directory"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubLogin(t, "alice", nil)

			home := filepath.Join(t.TempDir(), "gb")
			if _, err := Init(context.Background(), InitOptions{
				Home: home, SaveToken: true, Token: fixedToken("ghp_x"),
			}, nil); err != nil {
				t.Fatalf("Init: %v", err)
			}

			// Right after init, both directories are there.
			a, err := Open(home, nil)
			if err != nil {
				t.Fatalf("Open after init: %v", err)
			}
			dir := tt.dir(a.Config)
			a.Close()

			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}

			_, err = Open(home, nil)
			if err == nil {
				t.Fatal("Open succeeded without the directory")
			}
			for _, want := range []string{dir, "mounted", tt.setting, "not moved"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not mention %q:\n%v", want, err)
				}
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("Open created the directory (stat: %v)", err)
			}

			// A file in its place is a different mistake.
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Open(home, nil); err == nil || !strings.Contains(err.Error(), "is not a directory") {
				t.Errorf("Open with a file in its place: %v", err)
			}
		})
	}
}
