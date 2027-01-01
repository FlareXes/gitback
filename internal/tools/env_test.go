package tools

import (
	"os"
	"slices"
	"testing"
)

func TestEnv_passesOnOnlyWhatIsListed(t *testing.T) {

	for _, name := range inheritedVars {
		t.Setenv(name, "") // so that the test's end restores it
		os.Unsetenv(name)
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.example:3128")
	t.Setenv("GIT_SSL_CAINFO", "/etc/corp-ca.pem")
	t.Setenv("HOME", "/home/me")
	t.Setenv("PATH", "/evil")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	t.Setenv("LD_PRELOAD", "/evil.so")
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	t.Setenv("TAR_OPTIONS", "--exclude=*")

	want := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/dev/null",
		"LC_ALL=C",
		"HTTPS_PROXY=http://proxy.example:3128",
		"GIT_SSL_CAINFO=/etc/corp-ca.pem",
	}
	if got := Env(); !slices.Equal(got, want) {
		t.Errorf("Env() = %q\nwant    %q", got, want)
	}
}
