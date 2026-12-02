package mirror

import (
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

	e := newSyncEngine(t, "")
	e.protocols = "https" // the production value
	env := e.isolatedGitEnv()

	for _, gone := range []string{"GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_0", "GIT_CONFIG_VALUE_0", "GIT_DIR", "GIT_EXEC_PATH", "GIT_SSH_COMMAND"} {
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
