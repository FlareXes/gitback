package mirror

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
)

func envValue(env []string, key string) (string, int) {
	var value string
	n := 0
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			value = v
			n++
		}
	}
	return value, n
}

// The environment git runs in must not inherit anything that can steer it,
// and must switch the person's own git config off.
func TestIsolatedGitEnv(t *testing.T) {

	t.Setenv("GIT_CONFIG_GLOBAL", "/home/me/evil-config")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "credential.helper")
	t.Setenv("GIT_CONFIG_VALUE_0", "store")
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("GIT_EXEC_PATH", "/evil")
	t.Setenv("GIT_SSH_COMMAND", "evil")
	t.Setenv("GIT_ALLOW_PROTOCOL", "ext")
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	t.Setenv("GIT_SSL_CAINFO", "/etc/corp-ca.pem")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	t.Setenv("GIT_TEMPLATE_DIR", "/evil")

	e := newSyncEngine(t, "")
	e.protocols = "https" // the production value
	env := e.isolatedGitEnv()

	for _, gone := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_DIR", "GIT_EXEC_PATH", "GIT_SSH_COMMAND", "GIT_SSL_NO_VERIFY", "GIT_TEMPLATE_DIR"} {
		if _, n := envValue(env, gone); n != 0 {
			t.Errorf("%s was inherited", gone)
		}
	}

	for key, want := range map[string]string{
		"GIT_CONFIG_GLOBAL":   "/dev/null",
		"GIT_CONFIG_SYSTEM":   "/dev/null",
		"GIT_ALLOW_PROTOCOL":  "https",
		"HTTPS_PROXY":         "http://proxy.example:3128", // transport settings survive
		"GIT_SSL_CAINFO":      "/etc/corp-ca.pem",
		"GIT_CONFIG_NOSYSTEM": "1",
		"LC_ALL":              "C", // failures are classified by git's English text
	} {
		got, n := envValue(env, key)
		if n != 1 || got != want {
			t.Errorf("%s = %q (x%d), want %q once", key, got, n, want)
		}
	}
}

// The token reaches git through GIT_ASKPASS, and the isolation still applies
// to the environment that carries it.
func TestGitEnv_keepsTokenAndIsolation(t *testing.T) {
	e := newSyncEngine(t, "")
	e.token = "ghp_secret"

	env := e.gitEnv("/tmp/askpass")

	if v, n := envValue(env, "GITBACK_TOKEN"); n != 1 || v != "ghp_secret" {
		t.Errorf("GITBACK_TOKEN = %q x%d", v, n)
	}
	if v, n := envValue(env, "GIT_ASKPASS"); n != 1 || v != "/tmp/askpass" {
		t.Errorf("GIT_ASKPASS = %q x%d", v, n)
	}
	if v, _ := envValue(env, "GIT_CONFIG_GLOBAL"); v != "/dev/null" {
		t.Errorf("GIT_CONFIG_GLOBAL = %q", v)
	}
}

// End to end: a global git config that rewrites the remote must have no
// effect, and a global credential helper must never run. Without isolation
// the clone below goes to the rewritten (nonexistent) path and fails.
func TestClone_ignoresUserGitConfig(t *testing.T) {

	remote := makeRemote(t)

	home := t.TempDir()
	helperRan := filepath.Join(home, "helper-ran")

	gitconfig := "[url \"/nonexistent/\"]\n\tinsteadOf = " + filepath.Dir(remote) + "/\n" +
		"[credential]\n\thelper = !touch " + helperRan + "; true\n"

	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(gitconfig), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// Sanity check that the config really would have bitten.
	if out, err := exec.Command("git", "ls-remote", remote).CombinedOutput(); err == nil {
		t.Skipf("this git ignores insteadOf here; cannot demonstrate (output: %s)", out)
	}

	e := newSyncEngine(t, remote)
	repo := domain.Repo{Kind: domain.KindRepository, Owner: "o", Name: "r"}

	if err := e.cloneMirror(t.Context(), repo); err != nil {
		t.Fatalf("clone was affected by the user's git config: %v", err)
	}

	if _, err := os.Stat(helperRan); err == nil {
		t.Error("a credential helper from the user's git config ran")
	}
}

// If the helper script cannot be made executable, the half-made file must
// not stay in the temp directory.
func TestCreateAskPassScript_failureLeavesNothingBehind(t *testing.T) {

	old := chmodScript
	chmodScript = func(string, os.FileMode) error { return os.ErrPermission }
	t.Cleanup(func() { chmodScript = old })

	e := newSyncEngine(t, "")

	name, err := e.createAskPassScript()
	if err == nil {
		t.Fatalf("createAskPassScript() = %q, want an error", name)
	}
	if name != "" {
		t.Errorf("returned the name %q of a script that is not usable", name)
	}

	left, _ := os.ReadDir(e.paths.TempDir)
	if len(left) != 0 {
		t.Errorf("%d file(s) left in the temp directory after a failure", len(left))
	}
}

// The script gives the token to GitHub and to nobody else. git itself asks the
// questions here, so a git that words them differently fails this test.
func TestCreateAskPassScript_answersOnlyGitHub(t *testing.T) {

	e := newSyncEngine(t, "")
	e.token = "ghp_secret"

	name, err := e.createAskPassScript()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(name)

	body, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "ghp_secret") {
		t.Error("the token is written into the script")
	}

	for _, tt := range []struct {
		request string
		token   bool
	}{
		{"protocol=https\nhost=github.com\n", true},
		{"protocol=https\nhost=gist.github.com\n", true},
		{"protocol=http\nhost=github.com\n", false},
		{"protocol=https\nhost=github.com.example.com\n", false},
		{"protocol=https\nhost=example.com\n", false},
		{"protocol=http\nhost=proxy.example.com:3128\nusername=alice\n", false}, // a proxy
	} {
		cmd := exec.Command("git", "credential", "fill")
		cmd.Env = e.gitEnv(name)
		cmd.Stdin = strings.NewReader(tt.request + "\n")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git credential fill for %q: %v: %s", tt.request, err, out)
		}
		if got := strings.Contains(string(out), "password=ghp_secret\n"); got != tt.token {
			t.Errorf("for %q: got the token = %v, want %v\n%s", tt.request, got, tt.token, out)
		}
	}
}

// Scripts left by a killed run are removed when the next sync starts, and
// nothing else in the directory is touched.
func TestSync_removesAskPassScriptsLeftByAKilledRun(t *testing.T) {

	fn := func(context.Context, domain.Repo) error { return nil }
	e := poolEngine(t, 1, []string{fastRepo}, nil, fn)

	stale := filepath.Join(e.paths.TempDir, "gitback-askpass-123456")
	other := filepath.Join(e.paths.TempDir, "something-else")
	for _, f := range []string{stale, other} {
		if err := os.WriteFile(f, []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := e.Sync(t.Context()); err != nil {
		t.Fatalf("Sync() = %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the stale script is still there (stat error: %v)", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("an unrelated file was removed: %v", err)
	}
}

// On a shared or removable disk someone else may edit a mirror. Whatever they
// add, the mirror is only updated from its own repository.
func TestUpdateMirror_onlyFromItsOwnRepository(t *testing.T) {

	e := newSyncEngine(t, "")
	remote, other := makeRemote(t), makeRemote(t)
	e.remoteURL = func(domain.Repo) string { return remote }

	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("-C", other, "branch", "foreign")

	hookRan := filepath.Join(t.TempDir(), "ran")

	tests := []struct {
		name    string
		change  func(mirror string)
		refused bool
	}{
		{"another address", func(m string) { git("-C", m, "remote", "set-url", "origin", other) }, false},
		{"insteadOf", func(m string) { git("-C", m, "config", "url."+other+".insteadOf", remote) }, true},
		{"certificate checks off", func(m string) { git("-C", m, "config", "http.sslVerify", "false") }, true},
		{"certificate checks off for one site", func(m string) {
			git("-C", m, "config", "http.https://github.com/.sslVerify", "false")
		}, true},
		{"a harmless setting", func(m string) { git("-C", m, "config", "gc.auto", "0") }, false},
		{"another name for the remote", func(m string) { git("-C", m, "config", "--rename-section", "remote.origin", "remote.origin123") }, false},
		{"a second remote", func(m string) { git("-C", m, "remote", "add", "second", other) }, false},
		{"a hook", func(m string) {
			mkdirAll(t, filepath.Join(m, "hooks"))
			if err := os.WriteFile(filepath.Join(m, "hooks", "reference-transaction"), []byte("#!/bin/sh\n: > '"+hookRan+"'\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mirror := e.mirrorPath(testRepo)
			if err := os.RemoveAll(mirror); err != nil {
				t.Fatal(err)
			}
			if err := e.cloneMirror(t.Context(), testRepo); err != nil {
				t.Fatal(err)
			}
			tt.change(mirror)
			git("-C", remote, "branch", "-f", "new")
			defer git("-C", remote, "branch", "-D", "new")

			if err := e.updateMirror(t.Context(), testRepo); (err != nil) != tt.refused {
				t.Errorf("err = %v, want refused = %v", err, tt.refused)
			}

			refs, err := exec.Command("git", "-C", mirror, "for-each-ref").Output()
			if err != nil || strings.Contains(string(refs), "foreign") {
				t.Errorf("the mirror was updated from elsewhere (%v):\n%s", err, refs)
			}
			if updated := strings.Contains(string(refs), "refs/heads/new"); updated == tt.refused {
				t.Errorf("updated = %v, want %v:\n%s", updated, !tt.refused, refs)
			}
			if _, err := os.Stat(hookRan); err == nil {
				t.Error("the hook ran")
			}
		})
	}
}

// The mirrors can sit inside a repository of the person's own, such as a home
// directory kept in git. A damaged mirror must be replaced, and must not make
// git work on that repository instead.
func TestRefreshMirror_neverTouchesAParentRepository(t *testing.T) {

	git := func(t *testing.T, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}

	tests := []struct {
		name    string
		root    string // the mirror root, in the parent repository
		symlink bool   // the mirror is a symlink to a folder in the parent
	}{
		{"a plain path", "mirrors", false},
		{"a colon in the path", "mir:rors", false},
		{"the mirror is a symlink", "mirrors", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			parent := t.TempDir()
			e := newSyncEngine(t, makeRemote(t))
			e.cfg.Sync.Prune = true
			e.cfg.Storage.MirrorRoot = filepath.Join(parent, tt.root)

			if err := e.refreshMirror(t.Context(), testRepo); err != nil {
				t.Fatal(err)
			}
			mirror := e.mirrorPath(testRepo)
			if tt.symlink {
				moved := filepath.Join(parent, "moved.git")
				if err := os.Rename(mirror, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, mirror); err != nil {
					t.Fatal(err)
				}
			}

			// What a power cut can leave behind: git no longer sees a
			// repository there.
			if err := os.WriteFile(filepath.Join(mirror, "HEAD"), nil, 0o600); err != nil {
				t.Fatal(err)
			}

			git(t, "init", "-b", "mine", parent)
			git(t, "-C", parent, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false",
				"commit", "--allow-empty", "-m", "my work")
			before := git(t, "-C", parent, "for-each-ref")

			if err := e.refreshMirror(t.Context(), testRepo); err != nil {
				t.Errorf("the damaged mirror was not replaced: %v", err)
			}
			if after := git(t, "-C", parent, "for-each-ref"); after != before {
				t.Errorf("the parent repository was changed:\nbefore: %safter:  %s", before, after)
			}
			if dir := strings.TrimSpace(git(t, "-C", mirror, "rev-parse", "--git-dir")); dir != "." {
				t.Errorf("the mirror is not a repository; git uses %s", dir)
			}
		})
	}
}
