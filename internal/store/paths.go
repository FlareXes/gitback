package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/flarexes/gitback/internal/domain"
)

// HomeEnv names the environment variable that relocates the whole tree,
// the same as the --home flag (the flag wins).
const HomeEnv = "GITBACK_HOME"

// Paths is the complete, fixed filesystem geography for GitBack.
// None of these paths are user-configurable — they exist regardless of
// what a user puts in config.toml. Anything a user CAN configure (mirror
// root, snapshot output dir, workers, etc.) lives in config.Config instead.
type Paths struct {
	// Home is the absolute root of a relocated tree. Empty means the
	// default XDG layout.
	Home string

	ConfigDir  string
	ConfigFile string

	DataDir  string
	StateDir string
	LogDir   string

	TokenFile string
	LockFile  string
	TempDir   string

	MirrorsStateFile string

	// FsckStateFile records when each mirror last passed `git fsck`.
	FsckStateFile string
}

// Inventory is the file listing the repos of one kind that `gitback
// discover` found: repositories.txt or gists.txt, in the state directory.
func (p Paths) Inventory(kind domain.Kind) string {
	if kind == domain.KindGist {
		return filepath.Join(p.StateDir, "gists.txt")
	}
	return filepath.Join(p.StateDir, "repositories.txt")
}

// New resolves the default Paths: the XDG base directories, with the
// standard fallbacks under the user's home directory (see newFromEnv).
func New() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	return newFromEnv(home, os.Getenv), nil
}

// Resolve picks the Paths: the home flag, then GITBACK_HOME, then the
// XDG defaults.
func Resolve(flagHome string) (Paths, error) {
	home := flagHome
	if home == "" {
		home = os.Getenv(HomeEnv)
	}
	if home == "" {
		return New()
	}

	def, err := New()
	if err != nil {
		return Paths{}, err
	}
	return NewWithHome(home, def)
}

// NewWithHome builds the layout for a custom home: config, data, state and
// logs all live under dir, instead of being spread over the XDG directories.
// It is used for --home and GITBACK_HOME, for example to keep several
// independent installations or to put everything on one volume.
//
// dir is made absolute first. NewWithHome refuses a dir that equals, contains
// or lies inside any of the default directories in def, because two
// installations sharing a directory would share a lock, a token and
// mirrors.json without knowing it.
func NewWithHome(dir string, def Paths) (Paths, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home %q: %w", dir, err)
	}

	for _, d := range []string{def.ConfigDir, def.DataDir, def.LogDir} {
		if overlaps(abs, d) {
			return Paths{}, fmt.Errorf(
				"home %s overlaps the default GitBack directory %s; choose a directory outside it",
				abs, d,
			)
		}
	}

	stateDir := filepath.Join(abs, "state")
	return Paths{
		Home: abs,

		ConfigDir:  abs,
		ConfigFile: filepath.Join(abs, "config.toml"),

		DataDir:  abs,
		StateDir: stateDir,
		LogDir:   filepath.Join(abs, "logs"),

		TokenFile: filepath.Join(stateDir, "github.token"),
		LockFile:  filepath.Join(stateDir, "gitback.lock"),
		TempDir:   filepath.Join(stateDir, "tmp"),

		MirrorsStateFile: filepath.Join(stateDir, "mirrors.json"),
		FsckStateFile:    filepath.Join(stateDir, "fsck.json"),
	}, nil
}

// overlaps reports whether a and b are equal or one contains the other.
func overlaps(a, b string) bool {
	return insideOrEqual(a, b) || insideOrEqual(b, a)
}

// insideOrEqual reports whether path is dir or lies beneath it
// (component-wise). Equal paths count as inside, because for overlaps the
// same directory is the worst overlap of all.
func insideOrEqual(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// NewWithRoot builds a Paths rooted under a custom directory instead of
// the real $HOME, ignoring the XDG_* variables so the result never depends
// on the machine running the test. Intended for tests: pass t.TempDir().
func NewWithRoot(root string) Paths {
	return newFromEnv(root, func(string) string { return "" })
}

// xdgDir returns the GitBack directory under one XDG base directory.
//
// The XDG Base Directory spec says a variable that is unset, empty, or not an
// absolute path is ignored, so fallback (relative to home) is used then.
func xdgDir(getenv func(string) string, variable, home, fallback string) string {

	if base := getenv(variable); filepath.IsAbs(base) {
		return filepath.Join(base, "gitback")
	}

	return filepath.Join(home, fallback, "gitback")
}

// newFromEnv is where the default layout is defined. With none of the XDG_*
// variables set it gives:
//
//	config  ~/.config/gitback          (XDG_CONFIG_HOME)
//	data    ~/.local/share/gitback     (XDG_DATA_HOME)
//	logs    ~/.local/state/gitback     (XDG_STATE_HOME)
//
// state/ lives inside the data directory, and so does the lock file. They are
// not kept in a shared temporary directory, where another local user could
// pre-create the lock, redirect it, or hold it to stop backups.
func newFromEnv(home string, getenv func(string) string) Paths {
	configDir := xdgDir(getenv, "XDG_CONFIG_HOME", home, ".config")
	dataDir := xdgDir(getenv, "XDG_DATA_HOME", home, filepath.Join(".local", "share"))
	stateDir := filepath.Join(dataDir, "state")
	logDir := xdgDir(getenv, "XDG_STATE_HOME", home, filepath.Join(".local", "state"))

	return Paths{
		ConfigDir:  configDir,
		ConfigFile: filepath.Join(configDir, "config.toml"),

		DataDir:  dataDir,
		StateDir: stateDir,
		LogDir:   logDir,

		TokenFile: filepath.Join(stateDir, "github.token"),
		LockFile:  filepath.Join(stateDir, "gitback.lock"),
		TempDir:   filepath.Join(stateDir, "tmp"),

		MirrorsStateFile: filepath.Join(stateDir, "mirrors.json"),
		FsckStateFile:    filepath.Join(stateDir, "fsck.json"),
	}
}

// EnsureDirs creates every directory this Paths needs, owner-only. It is safe
// to call on every start, so a command still works after a directory was
// deleted by hand.
func (l Paths) EnsureDirs() error {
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
