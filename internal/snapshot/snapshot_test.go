package snapshot

import (
	"context"
	"errors"
	"fmt"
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
	"github.com/flarexes/gitback/internal/tools"
)

// A snapshot that dies partway (here: zstd hits a full disk after writing
// part of its output) must leave no .tar, .zst or .sha256 behind, and
// must be reported as disk full.
// toolDirFirst makes dir the first directory GitBack looks in for git, tar and
// zstd, until the test ends.
func toolDirFirst(t *testing.T, dir string) {
	t.Helper()
	t.Cleanup(tools.SetDirs(append([]string{dir}, tools.Dirs()...)...))
}

// fakeZstd puts a stand-in zstd first among the tool directories. Asked to compress (-c, stdin to
// stdout) it runs compress; asked to test an archive (-t) it runs test. Both
// are shell snippets; "cat" copies, as a compressor that found nothing to
// squeeze would.
func fakeZstd(t *testing.T, compress, test string) {
	t.Helper()

	shim := t.TempDir()
	script := "#!/bin/sh\ncase \"$*\" in\n*-t*)\n" + test + "\n;;\n*)\n" + compress + "\n;;\nesac\n"
	if err := os.WriteFile(filepath.Join(shim, "zstd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	toolDirFirst(t, shim)
}

func TestCreate_failedSnapshotLeavesNothingBehind(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	for _, dir := range []string{
		paths.StateDir, paths.LogDir,
		cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory,
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}

	// Fake zstd: write a little of the archive, then fail like a full disk.
	fakeZstd(t,
		"head -c 10\necho 'zstd: write error : No space left on device' >&2\nexit 1",
		"exit 0")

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

// testRepo is the repository the tests keep a mirror of: without any mirror,
// Create refuses.
var testRepo = domain.Repo{Kind: domain.KindRepository, Owner: "acme", Name: "api"}

// A snapshot contains exactly the mirrors and the mirror state. Other
// things that live under mirror_root (quarantined copies, the ownership
// marker) must stay out, and a GitHub owner that happens to be called
// "quarantine" must not be mistaken for the quarantine directory.
func TestTarArgs_archivesOnlyMirrorData(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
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

			args, err := New(&cfg, paths, nil, nil).tarArgs()
			if err != nil {
				t.Fatalf("tarArgs() error = %v", err)
			}

			// The archive goes to stdout, to be piped into zstd.
			out := filepath.Join(t.TempDir(), "snap.tar")
			file, err := os.Create(out)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("tar", args...)
			cmd.Stdout = file
			if err := cmd.Run(); err != nil {
				t.Fatalf("tar: %v", err)
			}
			file.Close()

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

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "exit 0")

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Snapshot.KeepLast = 1

	for _, dir := range []string{
		paths.StateDir, paths.LogDir,
		cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory,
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
		if _, partial, _ := domain.ParseSnapshotName(e.Name()); partial {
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

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "exit 0")

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory} {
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

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "echo 'Decoding error' >&2\nexit 1")

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	cfg.Snapshot.KeepLast = 1
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory} {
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

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "exit 0")

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory} {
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

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "exit 0")

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory} {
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

// snapshotFixture is a machine with one empty mirror tree and a state file,
// ready for Create.
func snapshotFixture(t *testing.T) (config.Config, store.Paths) {
	t.Helper()

	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)
	for _, dir := range []string{paths.StateDir, paths.LogDir, cfg.Mirrors().Live(testRepo), cfg.Snapshot.OutputDirectory} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SaveMirrors(paths.MirrorsStateFile, time.Now(), time.Now(), nil, nil); err != nil {
		t.Fatal(err)
	}
	return cfg, paths
}

// The uncompressed tar is never written to disk: while zstd runs, the only
// file in the snapshot directory is the archive being made, under its temporary
// name. This is what keeps the space needed at the archive's size, not that
// plus a full copy.
func TestCreate_theUncompressedTarNeverTouchesTheDisk(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	cfg, paths := snapshotFixture(t)

	seen := filepath.Join(t.TempDir(), "seen")
	fakeZstd(t, fmt.Sprintf("ls '%s' > '%s'\ncat", cfg.Snapshot.OutputDirectory, seen), "exit 0")

	if err := New(&cfg, paths, nil, nil).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	data, err := os.ReadFile(seen)
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(data))
	if len(names) != 1 || !strings.HasSuffix(names[0], ".tar.zst"+tempSuffix) {
		t.Errorf("while zstd ran the snapshot directory held %v, want only the archive being written", names)
	}
}

// tar failing (here: it is not allowed to read what it is asked to archive)
// must fail the snapshot, although zstd then finishes a valid archive of the
// truncated stream. Nothing may be left behind.
func TestCreate_tarFailingFailsTheSnapshot(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	cfg, paths := snapshotFixture(t)

	shim := t.TempDir()
	if err := os.WriteFile(filepath.Join(shim, "tar"), []byte("#!/bin/sh\nhead -c 5 /dev/zero\necho 'tar: cannot read it' >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	toolDirFirst(t, shim)
	fakeZstd(t, "cat", "exit 0")

	err := New(&cfg, paths, nil, nil).Create(context.Background(), false)
	if err == nil || !strings.Contains(err.Error(), "tar failed") {
		t.Fatalf("Create() error = %v, want a tar failure", err)
	}

	entries, _ := os.ReadDir(cfg.Snapshot.OutputDirectory)
	if len(entries) != 0 {
		t.Errorf("failed snapshot left %d file(s) behind", len(entries))
	}
}

// With the real zstd, the archive is a genuine .tar.zst that unpacks with the
// commands the README gives.
func TestCreate_realZstdRoundTrip(t *testing.T) {

	for _, tool := range []string{"tar", "zstd"} {
		if _, ok := tools.Lookup(tool); !ok {
			t.Skip(tool + " not installed")
		}
	}

	cfg, paths := snapshotFixture(t)

	member := filepath.Join(cfg.Mirrors().KindDir(domain.KindRepository), "acme", "api.git", "HEAD")
	if err := os.MkdirAll(filepath.Dir(member), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(member, []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := New(&cfg, paths, nil, nil).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	archives, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*.tar.zst"))
	if len(archives) != 1 {
		t.Fatalf("expected one archive, got %v", archives)
	}

	// The checksum file names the published archive, not the temporary one.
	check := exec.Command("sha256sum", "-c", filepath.Base(archives[0])+".sha256")
	check.Dir = cfg.Snapshot.OutputDirectory
	if out, err := check.CombinedOutput(); err != nil {
		t.Errorf("sha256sum -c: %v: %s", err, out)
	}

	out, err := exec.Command("sh", "-c", `zstd -dc "$1" | tar -tf -`, "sh", archives[0]).Output()
	if err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if !strings.Contains(string(out), "repositories/acme/api.git/HEAD") {
		t.Errorf("archive does not hold the mirror:\n%s", out)
	}
}

// A snapshot killed partway (kill -9, power cut) leaves a temporary file, and
// maybe its checksum. Retention must not count them, and the next snapshot
// removes them and nothing else.
func TestCreate_removesLeftoversOfAKilledRun(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	fakeZstd(t, "cat", "exit 0")
	cfg, paths := snapshotFixture(t)
	cfg.Snapshot.KeepLast = 2
	dir := cfg.Snapshot.OutputDirectory

	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	good := "2020-01-01T00-00-00Z.tar.zst"
	leftover := "2020-01-02T00-00-00Z.tar.zst"
	write(good)
	write(good + ".sha256")
	write(leftover + ".tmp")
	write(leftover + ".sha256")
	write("notes.tmp") // not ours
	write("photos.tar.zst.tmp")
	write("photos.tar.zst.sha256")

	if err := New(&cfg, paths, nil, nil).Create(context.Background(), false); err != nil {
		t.Fatalf("Create() error = %v", err)
	}

	for _, name := range []string{leftover + ".tmp", leftover + ".sha256"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was not removed", name)
		}
	}
	for _, name := range []string{good, good + ".sha256", "notes.tmp", "photos.tar.zst.tmp", "photos.tar.zst.sha256"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
}

// GNU tar takes extra options from TAR_OPTIONS, and one of them left a
// repository out of a snapshot that still passed as verified.
func TestCreate_ignoresTarOptions(t *testing.T) {

	if _, ok := tools.Lookup("tar"); !ok {
		t.Skip("tar not installed")
	}

	cfg, paths := snapshotFixture(t)
	if err := os.MkdirAll(cfg.Mirrors().Live(domain.Repo{Kind: domain.KindRepository, Owner: "alice", Name: "app"}), 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TAR_OPTIONS", "--exclude=app.git")
	fakeZstd(t, "cat", "exit 0") // so the "archive" is the plain tar

	if err := New(&cfg, paths, nil, nil).Create(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	archives, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*.tar.zst"))
	if len(archives) != 1 {
		t.Fatalf("archives = %v, want one", archives)
	}
	data, err := os.ReadFile(archives[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "alice/app.git/") {
		t.Error("TAR_OPTIONS left a mirror out of the snapshot")
	}
}

// Mirrors can be moved to another disk and linked from the mirror root. The
// snapshot must hold their files, not the link, and there must be no snapshot
// at all when that disk is not there.
func TestCreate_followsSymlinks(t *testing.T) {

	for _, tool := range []string{"tar", "zstd"} {
		if _, ok := tools.Lookup(tool); !ok {
			t.Skip(tool + " not installed")
		}
	}

	for _, linked := range []string{"repositories", "repositories/acme", "repositories/acme/api.git"} {
		t.Run(linked, func(t *testing.T) {

			cfg, paths := snapshotFixture(t)

			// Something else to store, so the missing disk is the only reason
			// to fail.
			for _, mirror := range []string{"repositories/acme/api.git", "gists/abc123.git"} {
				dir := filepath.Join(cfg.Storage.MirrorRoot, mirror)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			link := filepath.Join(cfg.Storage.MirrorRoot, linked)
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(link, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, link); err != nil {
				t.Fatal(err)
			}

			if err := New(&cfg, paths, nil, nil).Create(t.Context(), false); err != nil {
				t.Fatalf("Create() error = %v", err)
			}

			archives, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*.tar.zst"))
			if len(archives) != 1 {
				t.Fatalf("expected one archive, got %v", archives)
			}
			out, err := exec.Command("sh", "-c", `zstd -dc "$1" | tar -tf -`, "sh", archives[0]).Output()
			if err != nil {
				t.Fatalf("unpack: %v", err)
			}
			if !strings.Contains(string(out), "repositories/acme/api.git/HEAD") {
				t.Errorf("archive does not hold the mirror:\n%s", out)
			}

			// The disk is gone.
			for _, file := range []string{archives[0], archives[0] + ".sha256"} {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.RemoveAll(moved); err != nil {
				t.Fatal(err)
			}
			if err := New(&cfg, paths, nil, nil).Create(t.Context(), false); err == nil {
				t.Error("Create() succeeded without the linked mirrors")
			}
			if archives, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*.tar.zst*")); len(archives) != 0 {
				t.Errorf("a snapshot was left behind: %v", archives)
			}
		})
	}
}

// With a new or wrong mirror root there is nothing to store. An empty snapshot
// must not be made, because retention would then delete the good ones.
func TestCreate_withoutMirrorsIsRefused(t *testing.T) {

	for _, tool := range []string{"tar", "zstd"} {
		if _, ok := tools.Lookup(tool); !ok {
			t.Skip(tool + " not installed")
		}
	}

	cfg, paths := snapshotFixture(t)
	cfg.Snapshot.KeepLast = 1

	// The folders can be there without a mirror in them, and what a killed
	// clone leaves is not a mirror.
	mirror := cfg.Mirrors().Live(testRepo)
	if err := os.Rename(mirror, mirror+".tmp"); err != nil {
		t.Fatal(err)
	}

	good := filepath.Join(cfg.Snapshot.OutputDirectory, "2020-01-01T00-00-00Z.tar.zst")
	if err := os.WriteFile(good, []byte("good"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, force := range []bool{false, true} {
		err := New(&cfg, paths, nil, nil).Create(t.Context(), force)
		if err == nil || !strings.Contains(err.Error(), "no mirrors to snapshot") {
			t.Errorf("Create(force=%v) = %v, want a refusal", force, err)
		}
	}
	if archives, _ := filepath.Glob(filepath.Join(cfg.Snapshot.OutputDirectory, "*")); len(archives) != 1 || archives[0] != good {
		t.Errorf("snapshots on disk = %v, want only the good one", archives)
	}

	// Gists alone are enough.
	gist := domain.Repo{Kind: domain.KindGist, Name: "abc123"}
	if err := os.MkdirAll(cfg.Mirrors().Live(gist), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := New(&cfg, paths, nil, nil).Create(t.Context(), false); err != nil {
		t.Errorf("Create() with a gist = %v", err)
	}
}
