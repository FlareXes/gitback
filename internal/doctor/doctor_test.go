// internal/doctor/doctor_test.go

package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/ownership"
	"github.com/flarexes/gitback/internal/runtime"
)

// TestCheckTokenAvailable_envSet_succeedsWithoutFile guards against a
// false-positive doctor failure for an env-var-only setup — gitback
// init --use-env-token never creates a token file at all, and that's
// correct, not broken.
func TestCheckTokenAvailable_envSet_succeedsWithoutFile(t *testing.T) {

	layout := runtime.NewWithRoot(t.TempDir())
	t.Setenv("GITBACK_TOKEN", "env-token")

	check := checkTokenAvailable(layout.TokenFile)

	if !check.Success {
		t.Errorf("expected success when GITBACK_TOKEN is set, got failure: %s", check.Message)
	}
}

// TestCheckTokenAvailable_neitherPresent_fails confirms doctor still
// correctly flags a genuinely unconfigured installation.
func TestCheckTokenAvailable_neitherPresent_fails(t *testing.T) {

	layout := runtime.NewWithRoot(t.TempDir())
	t.Setenv("GITBACK_TOKEN", "")

	check := checkTokenAvailable(layout.TokenFile)

	if check.Success {
		t.Error("expected failure when neither GITBACK_TOKEN nor a token file is present")
	}
}

// TestCheckOwnership_reportsForeignOwnerWithoutClaiming: doctor flags a
// directory another instance owns and never creates a marker itself.
func TestCheckOwnership_reportsForeignOwnerWithoutClaiming(t *testing.T) {

	layout := runtime.NewWithRoot(t.TempDir())
	dir := t.TempDir()

	if c := checkOwnership("mirror ownership", dir, layout); !c.Success {
		t.Fatalf("unowned directory flagged: %s", c.Message)
	}
	if _, err := os.Stat(filepath.Join(dir, ownership.MarkerName)); err == nil {
		t.Fatal("doctor created a marker")
	}

	if err := ownership.Claim(dir, "/srv/other/config.toml"); err != nil {
		t.Fatal(err)
	}
	c := checkOwnership("mirror ownership", dir, layout)
	if c.Success || !strings.Contains(c.Message, "/srv/other/config.toml") || c.Recommendation == "" {
		t.Fatalf("foreign owner not reported usefully: %+v", c)
	}

	if err := os.WriteFile(filepath.Join(dir, ownership.MarkerName), []byte(layout.ConfigFile+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if c := checkOwnership("mirror ownership", dir, layout); !c.Success {
		t.Fatalf("own directory flagged: %s", c.Message)
	}
}
