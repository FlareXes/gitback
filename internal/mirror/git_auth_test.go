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

// The script answers git's two prompts, with the token taken from the
// environment and not written into the file.
func TestCreateAskPassScript_answersPromptsWithoutHoldingTheToken(t *testing.T) {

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

	for prompt, want := range map[string]string{
		"Username for 'https://github.com': ": "oauth2",
		"Password for 'https://github.com': ": "ghp_secret",
	} {
		cmd := exec.Command(name, prompt)
		cmd.Env = e.gitEnv(name)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("running the script for %q: %v", prompt, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Errorf("answer to %q = %q, want %q", prompt, got, want)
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
