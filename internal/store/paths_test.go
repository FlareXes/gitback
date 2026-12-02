package store_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/store"
)

// paths returns every path field of a Paths (Home excluded).
func paths(l store.Paths) map[string]string {
	out := map[string]string{}
	v := reflect.ValueOf(l)
	for i := 0; i < v.NumField(); i++ {
		if name := v.Type().Field(i).Name; name != "Home" {
			out[name] = v.Field(i).String()
		}
	}
	return out
}

func defaultPaths(t *testing.T) store.Paths {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(store.HomeEnv, "")
	l, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNewWithHome_everyPathIsInsideTheHome(t *testing.T) {
	def := defaultPaths(t)
	dir := filepath.Join(t.TempDir(), "backup")

	l, err := store.NewWithHome(dir, def)
	if err != nil {
		t.Fatal(err)
	}
	if l.Home != dir {
		t.Fatalf("Home = %q, want %q", l.Home, dir)
	}
	for name, p := range paths(l) {
		if p != dir && !strings.HasPrefix(p, dir+string(filepath.Separator)) {
			t.Errorf("%s = %s escapes the home %s", name, p, dir)
		}
	}
}

func TestNewWithHome_twoHomesShareNoPath(t *testing.T) {
	def := defaultPaths(t)
	root := t.TempDir()

	a, err := store.NewWithHome(filepath.Join(root, "a"), def)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.NewWithHome(filepath.Join(root, "b"), def)
	if err != nil {
		t.Fatal(err)
	}

	pb := paths(b)
	for name, p := range paths(a) {
		if p == pb[name] {
			t.Errorf("%s is shared between homes: %s", name, p)
		}
	}
}

func TestResolve_flagBeatsEnvBeatsDefault(t *testing.T) {
	def := defaultPaths(t)
	root := t.TempDir()
	flagHome := filepath.Join(root, "flag")
	envHome := filepath.Join(root, "env")

	got, err := store.Resolve("")
	if err != nil || got.Home != "" || got.ConfigFile != def.ConfigFile {
		t.Fatalf("no flag, no env: got Home=%q err=%v, want default paths", got.Home, err)
	}

	t.Setenv(store.HomeEnv, envHome)
	if got, _ := store.Resolve(""); got.Home != envHome {
		t.Errorf("env only: Home = %q, want %q", got.Home, envHome)
	}
	if got, _ := store.Resolve(flagHome); got.Home != flagHome {
		t.Errorf("flag and env: Home = %q, want flag %q", got.Home, flagHome)
	}
}

func TestNewWithHome_relativeHomeBecomesAbsolute(t *testing.T) {
	def := defaultPaths(t)
	l, err := store.NewWithHome("rel-home", def)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(l.Home) || !filepath.IsAbs(l.ConfigFile) {
		t.Fatalf("home not made absolute: %q", l.Home)
	}
}

func TestNewWithHome_refusesOverlapWithDefaultDirs(t *testing.T) {
	def := defaultPaths(t)

	cases := map[string]string{
		"equal config dir":   def.ConfigDir,
		"equal data dir":     def.DataDir,
		"equal log dir":      def.LogDir,
		"inside data dir":    filepath.Join(def.DataDir, "work"),
		"inside config dir":  filepath.Join(def.ConfigDir, "work"),
		"parent of data dir": filepath.Dir(def.DataDir),
	}
	for name, dir := range cases {
		if _, err := store.NewWithHome(dir, def); err == nil {
			t.Errorf("%s: %s was accepted", name, dir)
		}
	}

	// A sibling whose name merely starts with a default dir's name is fine.
	if _, err := store.NewWithHome(def.DataDir+"-real", def); err != nil {
		t.Errorf("sibling with shared name prefix rejected: %v", err)
	}
}

func TestDefaultConfig_followsTheHome(t *testing.T) {
	def := defaultPaths(t)
	dir := filepath.Join(t.TempDir(), "backup")
	l, err := store.NewWithHome(dir, def)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default(l)
	want := map[string]string{
		"mirror_root":      filepath.Join(dir, "mirrors"),
		"output_directory": filepath.Join(dir, "snapshots"),
	}
	if cfg.Storage.MirrorRoot != want["mirror_root"] || cfg.Snapshot.OutputDirectory != want["output_directory"] {
		t.Fatalf("defaults = %q, %q; want %v", cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory, want)
	}
}

func TestTwoHomesHoldTheirLocksAtOnce(t *testing.T) {
	def := defaultPaths(t)
	root := t.TempDir()

	var unlocks []func()
	for _, n := range []string{"a", "b"} {
		l, err := store.NewWithHome(filepath.Join(root, n), def)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		unlock, err := store.NewLocker(l.LockFile).Acquire()
		if err != nil {
			t.Fatalf("home %s could not lock while the other is held: %v", n, err)
		}
		unlocks = append(unlocks, func() { unlock() })
	}
	for _, u := range unlocks {
		u()
	}
}

// With no XDG_* variables set, the default paths are the ones GitBack has
// always used. Pinned here so a layout change is a visible edit to this test.
func TestNew_noXDGVariables_keepsTheHistoricPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(store.HomeEnv, "")
	for _, v := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME"} {
		t.Setenv(v, "")
	}

	p, err := store.New()
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{
		"ConfigFile":       filepath.Join(home, ".config", "gitback", "config.toml"),
		"TokenFile":        filepath.Join(home, ".local", "share", "gitback", "state", "github.token"),
		"MirrorsStateFile": filepath.Join(home, ".local", "share", "gitback", "state", "mirrors.json"),
		"LogDir":           filepath.Join(home, ".local", "state", "gitback"),
	}
	got := paths(p)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %q, want %q", name, got[name], w)
		}
	}

	stateDir := filepath.Join(home, ".local", "share", "gitback", "state")
	if want := filepath.Join(stateDir, "repositories.txt"); p.Inventory(domain.KindRepository) != want {
		t.Errorf("Inventory(repository) = %q, want %q", p.Inventory(domain.KindRepository), want)
	}
	if want := filepath.Join(stateDir, "gists.txt"); p.Inventory(domain.KindGist) != want {
		t.Errorf("Inventory(gist) = %q, want %q", p.Inventory(domain.KindGist), want)
	}
}

// The lock is inside the owner-only state directory, never in a shared one
// such as /tmp, in the default layout and under --home.
func TestLockFile_livesInTheStateDirectory(t *testing.T) {
	def := defaultPaths(t)

	custom, err := store.NewWithHome(filepath.Join(t.TempDir(), "h"), def)
	if err != nil {
		t.Fatal(err)
	}

	for name, p := range map[string]store.Paths{"default": def, "home": custom} {
		if want := filepath.Join(p.StateDir, "gitback.lock"); p.LockFile != want {
			t.Errorf("%s: LockFile = %q, want %q", name, p.LockFile, want)
		}
	}
}

func TestLocker_secondHolderIsRefusedUntilRelease(t *testing.T) {
	p := store.NewWithRoot(t.TempDir())
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}

	unlock, err := store.NewLocker(p.LockFile).Acquire()
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.NewLocker(p.LockFile).Acquire()
	if err == nil || !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), p.LockFile) {
		t.Fatalf("want an 'already running' error naming the lock, got %v", err)
	}

	unlock()

	again, err := store.NewLocker(p.LockFile).Acquire()
	if err != nil {
		t.Fatalf("lock should be free after release: %v", err)
	}
	again()
}

func TestLocker_realFaultIsNotReportedAsBusy(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-dir", "gitback.lock")

	_, err := store.NewLocker(missing).Acquire()
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "already running") {
		t.Fatalf("a missing directory is not a busy lock: %v", err)
	}
}

func TestNew_honoursAbsoluteXDGVariables(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(store.HomeEnv, "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(xdg, "cfg"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(xdg, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(xdg, "state"))

	p, err := store.New()
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(xdg, "cfg", "gitback", "config.toml"); p.ConfigFile != want {
		t.Errorf("ConfigFile = %q, want %q", p.ConfigFile, want)
	}
	if want := filepath.Join(xdg, "data", "gitback", "state", "mirrors.json"); p.MirrorsStateFile != want {
		t.Errorf("MirrorsStateFile = %q, want %q", p.MirrorsStateFile, want)
	}
	if want := filepath.Join(xdg, "state", "gitback"); p.LogDir != want {
		t.Errorf("LogDir = %q, want %q", p.LogDir, want)
	}
}

// The XDG spec says a relative or empty value is ignored, not used.
func TestNew_relativeXDGVariableIsIgnored(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(store.HomeEnv, "")
	t.Setenv("XDG_CONFIG_HOME", "relative/dir")

	p, err := store.New()
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(home, ".config", "gitback", "config.toml"); p.ConfigFile != want {
		t.Errorf("ConfigFile = %q, want %q", p.ConfigFile, want)
	}
}

// --home must stay independent of the XDG variables, and the overlap guard
// must use the XDG-derived defaults.
func TestResolve_homeRefusesOverlapWithXDGDefaults(t *testing.T) {
	xdg := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(store.HomeEnv, "")
	t.Setenv("XDG_DATA_HOME", filepath.Join(xdg, "data"))

	if _, err := store.Resolve(filepath.Join(xdg, "data", "gitback", "inner")); err == nil {
		t.Error("want an error for a --home inside the XDG data directory")
	}
}
