package mirror

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/tools"
)

// exitError runs a real process that exits with the given code, so the test
// uses a genuine *exec.ExitError rather than a hand-built one.
func exitError(t *testing.T, code string) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit "+code).Run()
	if err == nil {
		t.Fatalf("exit %s unexpectedly succeeded", code)
	}
	return err
}

func TestClassifyFsckFailure(t *testing.T) {

	killed := exec.Command("sh", "-c", "kill -9 $$")
	killedErr := killed.Run()

	tests := []struct {
		name    string
		err     error
		output  string
		corrupt bool
	}{
		{"errors found", exitError(t, "1"), "error: object file is empty", true},
		{"errors found, silent", exitError(t, "2"), "", true},
		{"git missing", &exec.Error{Name: "git", Err: exec.ErrNotFound}, "", false},
		{"killed by signal", killedErr, "", false},
		{"dubious ownership", exitError(t, "128"), "fatal: detected dubious ownership in repository at '/x'", false},
		{"permission denied", exitError(t, "128"), "error: unable to open: Permission denied", false},
		{"out of memory", exitError(t, "128"), "fatal: Out of memory, malloc failed", false},
		{"not a repository is damage", exitError(t, "128"), "fatal: not a git repository", true},
		{"fatal bad object is damage", exitError(t, "128"), "fatal: loose object abc is corrupt", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "killed by signal" && killedErr == nil {
				t.Skip("could not simulate a signal")
			}
			got := classifyFsckFailure(tt.err, tt.output)

			if gotCorrupt := errors.Is(got, ErrMirrorCorrupt); gotCorrupt != tt.corrupt {
				t.Errorf("corrupt = %v, want %v (err: %v)", gotCorrupt, tt.corrupt, got)
			}
			if gotUnverifiable := errors.Is(got, ErrMirrorUnverifiable); gotUnverifiable == tt.corrupt {
				t.Errorf("unverifiable = %v, want %v", gotUnverifiable, !tt.corrupt)
			}
		})
	}
}

// With git missing, a healthy mirror must be left where it is,
// not moved to quarantine. This is the end-to-end form of the bug: before,
// any fsck failure meant "corrupt".
func TestRefreshMirror_gitMissingDoesNotQuarantine(t *testing.T) {
	cfg, paths := orphanFixture(t, nil)
	e := newEngine(t, cfg, paths)
	repo, err := domain.ParseCloneURL(domain.KindRepository, "https://github.com/alice/utils.git")
	if err != nil {
		t.Fatal(err)
	}

	target := e.mirrorPath(repo)
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "HEAD")
	if err := os.WriteFile(marker, []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(tools.SetDirs(t.TempDir())) // no git anywhere

	err = e.refreshMirror(context.Background(), repo)
	if !errors.Is(err, ErrMirrorUnverifiable) {
		t.Fatalf("err = %v, want ErrMirrorUnverifiable", err)
	}

	if _, statErr := os.Stat(marker); statErr != nil {
		t.Errorf("mirror was disturbed: %v", statErr)
	}
	if _, statErr := os.Stat(cfg.Mirrors().Quarantined(repo)); statErr == nil {
		t.Error("mirror was quarantined although git could not run")
	}
}
