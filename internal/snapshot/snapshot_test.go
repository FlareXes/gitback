package snapshot

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

// A snapshot that dies partway (here: zstd hits a full disk after writing
// part of its output) must leave no .tar, .zst or .sha256 behind, and
// must be reported as disk full.
func TestCreate_failedSnapshotLeavesNothingBehind(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	for _, dir := range []string{
		paths.StateDir, paths.LogDir,
		cfg.Storage.MirrorRoot, cfg.Snapshot.OutputDirectory,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	// Fake zstd: write a partial output next to the input (the tar file
	// is the LAST argument; earlier ones are flags like -T2), then fail
	// like a full disk.
	shim := t.TempDir()
	script := "#!/bin/sh\nfor f; do :; done\nhead -c 10 \"$f\" > \"$f.zst\"\n" +
		"echo 'zstd: write error : No space left on device' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	logger, err := logging.New(paths.LogDir, "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	err = New(&cfg, paths, logger, nil).Create(context.Background(), false)

	if !store.IsDiskFull(err) {
		t.Errorf("Create() error = %v, want a disk-full error", err)
	}

	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("failed snapshot left files behind: %v", names)
	}
}

// A snapshot contains exactly the mirrors and the mirror state. Other
// things that live under mirror_root (quarantined copies, the ownership
// marker) must stay out, and a GitHub owner that happens to be called
// "quarantine" must not be mistaken for the quarantine directory.
func TestCreateTar_archivesOnlyMirrorData(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	for _, withGists := range []bool{true, false} {

		name := "with gists"
		if !withGists {
			name = "without a gists directory"
		}

		t.Run(name, func(t *testing.T) {

			paths := store.NewWithRoot(t.TempDir())
			cfg := config.Default(paths)
			base := filepath.Base(cfg.Storage.MirrorRoot)
			stateFile := filepath.Base(paths.MirrorsStateFile)

			// Written to disk: [path on disk] -> [member name expected in the archive, "" if none]
			files := map[string]string{
				filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "acme", "api.git", "HEAD"):        base + "/repositories/acme/api.git/HEAD",
				filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "quarantine", "tool.git", "HEAD"): base + "/repositories/quarantine/tool.git/HEAD",
				paths.MirrorsStateFile: stateFile,

				filepath.Join(cfg.Mirrors().QuarantineDir(), "repositories", "acme", "broken.git", "HEAD"): "",
				filepath.Join(cfg.Storage.MirrorRoot, ".gitback-owner"):                                    "",
			}
			if withGists {
				files[filepath.Join(cfg.Mirrors().KindDir(domain.KindGist), "abc123.git", "HEAD")] = base + "/gists/abc123.git/HEAD"
			}

			for path := range files {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			out := filepath.Join(t.TempDir(), "snap.tar")

			if err := New(&cfg, paths, nil, nil).createTar(context.Background(), out); err != nil {
				t.Fatalf("createTar() error = %v", err)
			}

			listing, err := exec.Command("tar", "-tf", out).Output()
			if err != nil {
				t.Fatalf("list archive: %v", err)
			}

			got := map[string]bool{}
			for _, line := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
				got[line] = true
			}

			for _, member := range files {
				if member != "" && !got[member] {
					t.Errorf("archive is missing %q", member)
				}
			}

			for member := range got {
				if strings.HasPrefix(member, base+"/quarantine") || strings.HasSuffix(member, ".gitback-owner") {
					t.Errorf("archive must not contain %q", member)
				}
			}
		})
	}
}

// A failed gist must stop a snapshot just as a failed repository does, and
// with --force the snapshot is made but marked partial and never prunes.
func TestCreate_failedGistMakesSnapshotPartial(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	// A stand-in zstd that honours "-o OUTPUT INPUT", the way snapshot calls
	// the real one, so this test needs no zstd binary.
	shim := t.TempDir()
	script := "#!/bin/sh\nout=\ntest=\nwhile [ $# -gt 1 ]; do\n  if [ \"$1\" = -o ]; then out=$2; shift; fi\n  if [ \"$1\" = -t ]; then test=1; fi\n  shift\ndone\n[ -n \"$test\" ] && exit 0\ncp \"$1\" \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Snapshot.KeepLast = 1

	for _, dir := range []string{
		paths.StateDir, paths.LogDir,
		cfg.Mirrors().KindDir(domain.KindRepository), cfg.Snapshot.OutputDirectory,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	gist := domain.Outcome{Key: "gist/abc123", LastSuccess: false, Error: "boom"}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, []domain.Outcome{gist}); err != nil {
		t.Fatal(err)
	}

	// An older complete snapshot that retention=1 would normally replace.
	older := filepath.Join(cfg.Snapshot.OutputDirectory, "2020-01-01T00-00-00Z.tar.zst")
	if err := os.WriteFile(older, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	engine := New(&cfg, paths, nil, nil)

	// Without --force: refused, and the message names the gist.
	err := engine.Create(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "gist/abc123") {
		t.Fatalf("Create(force=false) error = %v, want a refusal naming gist/abc123", err)
	}

	// With --force: a partial snapshot is written and retention is skipped.
	// The snapshot is written, and the result says it is partial.
	var partialErr *domain.PartialError
	if err := engine.Create(context.Background(), true); !errors.As(err, &partialErr) {
		t.Fatalf("Create(force=true) error = %v, want a *domain.PartialError", err)
	}

	var partials int
	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	for _, e := range entries {
		if isPartial(e.Name()) && strings.HasSuffix(e.Name(), archiveSuffix) {
			partials++
		}
	}
	if partials != 1 {
		t.Errorf("found %d partial snapshots, want 1", partials)
	}
	if _, err := os.Stat(older); err != nil {
		t.Errorf("a partial snapshot pruned an older complete one: %v", err)
	}
}

// Snapshots hold every private repository the account has, so they must be
// readable by their owner only, whatever the process umask says.
func TestCreate_snapshotFilesAreOwnerOnly(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	shim := t.TempDir()
	script := "#!/bin/sh\nout=\ntest=\nwhile [ $# -gt 1 ]; do\n  if [ \"$1\" = -o ]; then out=$2; shift; fi\n  if [ \"$1\" = -t ]; then test=1; fi\n  shift\ndone\n[ -n \"$test\" ] && exit 0\ncp \"$1\" \"$out\"\nchmod 644 \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().KindDir(domain.KindRepository), cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	// A permissive umask, as many systems and services run with.
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)

	if err := New(&cfg, paths, nil, nil).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if len(entries) != 2 { // archive + checksum
		t.Fatalf("expected archive and checksum, got %d entries", len(entries))
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s has mode %o, want 600", e.Name(), mode)
		}
	}
}

// A corrupt archive must fail the snapshot, leave nothing behind, and not
// reach retention.
func TestCreate_archiveFailingItsTestIsRejected(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	shim := t.TempDir()
	script := "#!/bin/sh\nout=\ntest=\nwhile [ $# -gt 1 ]; do\n  if [ \"$1\" = -o ]; then out=$2; shift; fi\n  if [ \"$1\" = -t ]; then test=1; fi\n  shift\ndone\nif [ -n \"$test\" ]; then echo 'Decoding error' >&2; exit 1; fi\ncp \"$1\" \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Snapshot.KeepLast = 1
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().KindDir(domain.KindRepository), cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	older := filepath.Join(cfg.Snapshot.OutputDirectory, "2020-01-01T00-00-00Z.tar.zst")
	if err := os.WriteFile(older, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := New(&cfg, paths, nil, nil).Create(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "integrity test") {
		t.Fatalf("Create() error = %v, want an integrity-test failure", err)
	}

	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if len(entries) != 1 || entries[0].Name() != filepath.Base(older) {
		t.Errorf("directory should hold only the older snapshot, got %v", entries)
	}
}

// The log must say how big the snapshot is, that it passed its integrity
// test, and what its SHA-256 is, and that digest must be the one in the
// checksum file.
func TestCreate_logsSizeIntegrityTestAndDigest(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	shim := t.TempDir()
	script := "#!/bin/sh\nout=\ntest=\nwhile [ $# -gt 1 ]; do\n  if [ \"$1\" = -o ]; then out=$2; shift; fi\n  if [ \"$1\" = -t ]; then test=1; fi\n  shift\ndone\n[ -n \"$test\" ] && exit 0\ncp \"$1\" \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().KindDir(domain.KindRepository), cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	logger, err := logging.New(paths.LogDir, paths.Home, 1, 30)
	if err != nil {
		t.Fatal(err)
	}

	if err := New(&cfg, paths, logger, nil).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}

	files, _ := filepath.Glob(filepath.Join(paths.LogDir, "*"))
	var log strings.Builder
	for _, f := range files {
		if data, err := os.ReadFile(f); err == nil {
			log.Write(data)
		}
	}
	text := log.String()

	if !strings.Contains(text, `"event":"snapshot.archive_tested"`) {
		t.Error("no snapshot.archive_tested entry in the log")
	}

	var summary string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, `"event":"snapshot.summary"`) {
			summary = line
		}
	}
	if summary == "" {
		t.Fatalf("no snapshot.summary in the log:\n%s", text)
	}
	if !strings.Contains(summary, `"size_bytes":`) {
		t.Errorf("summary lacks size_bytes: %s", summary)
	}

	// The digest in the log is the digest in the checksum file.
	sums, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*.sha256"))
	if len(sums) != 1 {
		t.Fatalf("expected one checksum file, got %v", sums)
	}
	content, err := os.ReadFile(sums[0])
	if err != nil {
		t.Fatal(err)
	}
	digest := strings.Fields(string(content))[0]
	if !strings.Contains(summary, `"sha256":"`+digest+`"`) {
		t.Errorf("summary does not carry the checksum file's digest %s: %s", digest, summary)
	}
}

// A snapshot reports its stage: opened, the file it wrote, and a one-line
// result that says it was verified.
func TestCreate_reportsItsStage(t *testing.T) {

	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("tar not installed")
	}

	// A stand-in zstd that copies, as in the owner-only test above.
	shim := t.TempDir()
	script := "#!/bin/sh\nout=\ntest=\nwhile [ $# -gt 1 ]; do\n  if [ \"$1\" = -o ]; then out=$2; shift; fi\n  if [ \"$1\" = -t ]; then test=1; fi\n  shift\ndone\n[ -n \"$test\" ] && exit 0\ncp \"$1\" \"$out\"\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().KindDir(domain.KindRepository), cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	var events []domain.Event
	progress := func(e domain.Event) { events = append(events, e) }

	if err := New(&cfg, paths, nil, progress).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	var started, finished int
	var note, result string
	for _, e := range events {
		switch e.Kind {
		case domain.EventStageStarted:
			if e.Stage == domain.StageSnapshot {
				started++
			}
		case domain.EventNote:
			note = e.Text
		case domain.EventStageFinished:
			finished++
			result = e.Text
		}
	}

	if started != 1 || finished != 1 {
		t.Fatalf("stage started %d times and finished %d times, want once each", started, finished)
	}
	if !strings.HasSuffix(note, ".tar.zst") {
		t.Errorf("the note should name the archive, got %q", note)
	}
	if !strings.HasSuffix(result, " · verified") {
		t.Errorf("the result should say it was verified, got %q", result)
	}
}
