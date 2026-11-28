// internal/runtime/home_test.go

package runtime_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/lock"
	"github.com/flarexes/gitback/internal/runtime"
)

// paths returns every path field of a Layout (Home excluded).
func paths(l runtime.Layout) map[string]string {
	out := map[string]string{}
	v := reflect.ValueOf(l)
	for i := 0; i < v.NumField(); i++ {
		if name := v.Type().Field(i).Name; name != "Home" {
			out[name] = v.Field(i).String()
		}
	}
	return out
}

func defaultLayout(t *testing.T) runtime.Layout {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv(runtime.HomeEnv, "")
	l, err := runtime.New()
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNewWithHome_everyPathIsInsideTheHome(t *testing.T) {
	def := defaultLayout(t)
	dir := filepath.Join(t.TempDir(), "backup")

	l, err := runtime.NewWithHome(dir, def)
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
	def := defaultLayout(t)
	root := t.TempDir()

	a, err := runtime.NewWithHome(filepath.Join(root, "a"), def)
	if err != nil {
		t.Fatal(err)
	}
	b, err := runtime.NewWithHome(filepath.Join(root, "b"), def)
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
	def := defaultLayout(t)
	root := t.TempDir()
	flagHome := filepath.Join(root, "flag")
	envHome := filepath.Join(root, "env")

	got, err := runtime.Resolve("")
	if err != nil || got.Home != "" || got.ConfigFile != def.ConfigFile {
		t.Fatalf("no flag, no env: got Home=%q err=%v, want default layout", got.Home, err)
	}

	t.Setenv(runtime.HomeEnv, envHome)
	if got, _ := runtime.Resolve(""); got.Home != envHome {
		t.Errorf("env only: Home = %q, want %q", got.Home, envHome)
	}
	if got, _ := runtime.Resolve(flagHome); got.Home != flagHome {
		t.Errorf("flag and env: Home = %q, want flag %q", got.Home, flagHome)
	}
}

func TestNewWithHome_relativeHomeBecomesAbsolute(t *testing.T) {
	def := defaultLayout(t)
	l, err := runtime.NewWithHome("rel-home", def)
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(l.Home) || !filepath.IsAbs(l.ConfigFile) {
		t.Fatalf("home not made absolute: %q", l.Home)
	}
}

func TestNewWithHome_refusesOverlapWithDefaultDirs(t *testing.T) {
	def := defaultLayout(t)

	cases := map[string]string{
		"equal config dir":   def.ConfigDir,
		"equal data dir":     def.DataDir,
		"equal log dir":      def.LogDir,
		"inside data dir":    filepath.Join(def.DataDir, "work"),
		"inside config dir":  filepath.Join(def.ConfigDir, "work"),
		"parent of data dir": filepath.Dir(def.DataDir),
	}
	for name, dir := range cases {
		if _, err := runtime.NewWithHome(dir, def); err == nil {
			t.Errorf("%s: %s was accepted", name, dir)
		}
	}

	// A sibling whose name merely starts with a default dir's name is fine.
	if _, err := runtime.NewWithHome(def.DataDir+"-real", def); err != nil {
		t.Errorf("sibling with shared name prefix rejected: %v", err)
	}
}

func TestDefaultConfig_followsTheHome(t *testing.T) {
	def := defaultLayout(t)
	dir := filepath.Join(t.TempDir(), "backup")
	l, err := runtime.NewWithHome(dir, def)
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
	def := defaultLayout(t)
	root := t.TempDir()

	var unlocks []func()
	for _, n := range []string{"a", "b"} {
		l, err := runtime.NewWithHome(filepath.Join(root, n), def)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		unlock, err := lock.New(l.LockFile).Acquire()
		if err != nil {
			t.Fatalf("home %s could not lock while the other is held: %v", n, err)
		}
		unlocks = append(unlocks, func() { unlock() })
	}
	for _, u := range unlocks {
		u()
	}
}
