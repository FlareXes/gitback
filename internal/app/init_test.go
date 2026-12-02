package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/flarexes/gitback/internal/store"
)

// stubLogin makes token verification succeed (or fail) without GitHub.
func stubLogin(t *testing.T, login string, err error) {
	t.Helper()

	old := verifyToken
	verifyToken = func(context.Context, string) (string, error) { return login, err }
	t.Cleanup(func() { verifyToken = old })
}

func fixedToken(token string) func() (string, error) {
	return func() (string, error) { return token, nil }
}

func TestInit_rejectedTokenWritesNothing(t *testing.T) {
	stubLogin(t, "", errors.New("github authentication failed: bad credentials"))

	home := filepath.Join(t.TempDir(), "gb")

	_, err := Init(context.Background(), InitOptions{
		Home: home, SaveToken: true, Token: fixedToken("ghp_bad"),
	}, nil)
	if err == nil {
		t.Fatal("a rejected token must fail init")
	}

	paths, _ := store.Resolve(home)
	for _, f := range []string{paths.TokenFile, paths.ConfigFile} {
		if _, statErr := os.Stat(f); !os.IsNotExist(statErr) {
			t.Errorf("%s exists after a rejected token (stat: %v)", f, statErr)
		}
	}
}

func TestInit_savesTheTokenOwnerOnlyEvenOverALoosenedFile(t *testing.T) {
	stubLogin(t, "alice", nil)

	home := filepath.Join(t.TempDir(), "gb")
	paths, _ := store.Resolve(home)

	// An earlier installation whose token file was made world-readable.
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.TokenFile, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Init(context.Background(), InitOptions{
		Home: home, Force: true, SaveToken: true, Token: fixedToken("ghp_new"),
	}, nil)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if result.Login != "alice" {
		t.Errorf("Login = %q", result.Login)
	}

	info, err := os.Stat(paths.TokenFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("token file mode = %v, want 0600", info.Mode().Perm())
	}

	got, _ := os.ReadFile(paths.TokenFile)
	if string(got) != "ghp_new\n" {
		t.Errorf("token file = %q", got)
	}

	// No stray temporary files left beside it.
	entries, _ := os.ReadDir(filepath.Dir(paths.TokenFile))
	for _, e := range entries {
		if len(e.Name()) > 8 && e.Name()[:8] == ".gitback" {
			t.Errorf("temporary file left behind: %s", e.Name())
		}
	}
}

func TestInit_envTokenIsNeverWritten(t *testing.T) {
	stubLogin(t, "alice", nil)

	home := filepath.Join(t.TempDir(), "gb")

	if _, err := Init(context.Background(), InitOptions{
		Home: home, SaveToken: false, Token: fixedToken("ghp_env"),
	}, nil); err != nil {
		t.Fatalf("Init: %v", err)
	}

	paths, _ := store.Resolve(home)
	if _, err := os.Stat(paths.TokenFile); !os.IsNotExist(err) {
		t.Fatalf("the token file must not exist when the token comes from the environment (stat: %v)", err)
	}
}
