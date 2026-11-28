// internal/runtime/layout.go

package runtime

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// HomeEnv names the environment variable that relocates the whole tree,
// the same as the --home flag (the flag wins).
const HomeEnv = "GITBACK_HOME"

// Layout is the complete, fixed filesystem geography for GitBack.
// None of these paths are user-configurable — they exist regardless of
// what a user puts in config.toml. Anything a user CAN configure (mirror
// root, snapshot output dir, workers, etc.) lives in config.Config instead.
type Layout struct {
	// Home is the absolute root of a relocated tree. Empty means the
	// default XDG-style layout.
	Home string

	ConfigDir  string
	ConfigFile string

	DataDir  string
	StateDir string
	LogDir   string

	TokenFile string
	LockFile  string
	TempDir   string

	MirrorsStateFile        string
	RepositoryInventoryFile string
	GistInventoryFile       string
}

// New resolves Layout from the OS home directory (XDG-style conventions).
func New() (Layout, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Layout{}, err
	}
	return newFromRoot(home, os.TempDir()), nil
}

// Resolve picks the layout: home flag, then GITBACK_HOME, then the default.
func Resolve(flagHome string) (Layout, error) {
	home := flagHome
	if home == "" {
		home = os.Getenv(HomeEnv)
	}
	if home == "" {
		return New()
	}

	def, err := New()
	if err != nil {
		return Layout{}, err
	}
	return NewWithHome(home, def)
}

// NewWithHome builds the flat layout under dir. It refuses a dir that
// overlaps the default layout, so a home and the default instance can
// never share state.
func NewWithHome(dir string, def Layout) (Layout, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Layout{}, fmt.Errorf("resolve home %q: %w", dir, err)
	}

	for _, d := range []string{def.ConfigDir, def.DataDir, def.LogDir} {
		if overlaps(abs, d) {
			return Layout{}, fmt.Errorf(
				"home %s overlaps the default GitBack directory %s; choose a directory outside it",
				abs, d,
			)
		}
	}

	stateDir := filepath.Join(abs, "state")
	return Layout{
		Home: abs,

		ConfigDir:  abs,
		ConfigFile: filepath.Join(abs, "config.toml"),

		DataDir:  abs,
		StateDir: stateDir,
		LogDir:   filepath.Join(abs, "logs"),

		TokenFile: filepath.Join(stateDir, "github.token"),
		LockFile:  filepath.Join(abs, "gitback.lock"),
		TempDir:   filepath.Join(stateDir, "tmp"),

		MirrorsStateFile:        filepath.Join(stateDir, "mirrors.json"),
		RepositoryInventoryFile: filepath.Join(stateDir, "repositories.txt"),
		GistInventoryFile:       filepath.Join(stateDir, "gists.txt"),
	}, nil
}

// overlaps reports whether a and b are equal or one contains the other.
func overlaps(a, b string) bool {
	return within(a, b) || within(b, a)
}

// within reports whether path is dir or lies beneath it (component-wise).
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// NewWithRoot builds a Layout rooted under a custom directory instead of
// the real $HOME. Intended for tests: pass t.TempDir().
func NewWithRoot(root string) Layout {
	return newFromRoot(root, root)
}

func newFromRoot(home, tmp string) Layout {
	configDir := filepath.Join(home, ".config", "gitback")
	dataDir := filepath.Join(home, ".local", "share", "gitback")
	stateDir := filepath.Join(dataDir, "state")
	logDir := filepath.Join(home, ".local", "state", "gitback")

	return Layout{
		ConfigDir:  configDir,
		ConfigFile: filepath.Join(configDir, "config.toml"),

		DataDir:  dataDir,
		StateDir: stateDir,
		LogDir:   logDir,

		TokenFile: filepath.Join(stateDir, "github.token"),
		LockFile:  filepath.Join(tmp, "gitback.lock"),
		TempDir:   filepath.Join(stateDir, "tmp"),

		MirrorsStateFile:        filepath.Join(stateDir, "mirrors.json"),
		RepositoryInventoryFile: filepath.Join(stateDir, "repositories.txt"),
		GistInventoryFile:       filepath.Join(stateDir, "gists.txt"),
	}
}

// EnsureDirs creates every directory this Layout needs. Missing directories
// are treated as recoverable — commands like `gitback sync` should work
// again even if state/gitback dirs were deleted out from under GitBack.
func (l Layout) EnsureDirs() error {
	dirs := []string{
		l.ConfigDir,
		l.DataDir,
		l.StateDir,
		l.LogDir,
		l.TempDir,
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return nil
}
