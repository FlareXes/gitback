package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
	"github.com/flarexes/gitback/internal/tools"
)

// Engine creates snapshots. It holds the configuration, the paths and the
// logger it needs; Create is its one operation, and now is replaced in tests
// to control the timestamp.
type Engine struct {
	cfg    *config.Config
	paths  store.Paths
	logger *logging.Logger

	// now is the clock, replaced in tests.
	now func() time.Time

	// progress receives the lines shown to the person creating the
	// snapshot. Nil discards them.
	progress domain.Progress
}

// New returns an Engine. progress may be nil.
func New(cfg *config.Config, paths store.Paths, logger *logging.Logger, progress domain.Progress) *Engine {
	return &Engine{
		cfg:      cfg,
		paths:    paths,
		logger:   logger,
		now:      time.Now,
		progress: progress,
	}
}

// Create writes one snapshot of the mirrors into the snapshot directory as
// <time>.tar.zst, with a <time>.tar.zst.sha256 file beside it. It runs these
// steps, and stops at the first that fails:
//
//  1. Check that tar and zstd are installed.
//  2. Check that the last sync left no failed mirror (verifyMirrors), and
//     that there are mirrors at all (hasMirrors).
//  3. Choose the file name from the current time, and refuse if it exists.
//  4. Stream tar into zstd to write <name>.tmp (writeArchive).
//  5. Test it with `zstd -t`.
//  6. Write the checksum file.
//  7. Rename <name>.tmp to <name>, so <name> only ever holds a whole snapshot.
//  8. Apply retention (not for partial snapshots).
//
// If some mirrors failed their last sync, step 2 stops the run unless force
// is set. A forced snapshot is named <time>.partial.tar.zst, is still tested
// and checksummed, and makes Create return a *domain.PartialError after it
// succeeds, so the caller can report it without calling it a failure.
//
// A full disk shows up as a failure of tar or zstd and is reported as such.
// On any failure the temporary file and checksum are removed. A killed process
// cannot do that, so the next Create removes what it left. Create holds no
// lock of its own; the caller holds the run lock.
func (e *Engine) Create(ctx context.Context, force bool) error {

	start := time.Now()

	e.progress.StageStarted(domain.StageSnapshot)

	// Missing tar or zstd is cheapest to report before any work is done.
	if err := e.verifyDependencies(); err != nil {

		return err
	}

	// Before writing: a leftover can be as large as a snapshot.
	removeLeftovers(e.cfg.Snapshot.OutputDirectory)

	// partial is set when some mirrors are failing and force went ahead
	// anyway. Such a snapshot is still worth having, because a failing mirror
	// keeps its last good copy, but it is named differently and never runs
	// retention, so it cannot push good snapshots out.
	partial := false

	e.progress.Working("verifying mirrors")
	unhealthy := 0
	if err := e.verifyMirrors(); err != nil {

		e.logger.Emit(logging.Events.Snapshot.VerificationFailed, logging.WithError(err))

		if !force {
			return err
		}

		// A second entry, so the log shows that the failure was overridden
		// on purpose and not ignored.
		e.logger.Emit(
			logging.Events.Snapshot.VerificationFailed,
			logging.WithRemediation("--force enabled; continuing despite verification failure"),
		)

		partial = true

		var u *unhealthyMirrors
		if errors.As(err, &u) {
			unhealthy = u.count
		}
	}

	// --force does not override this: there is nothing to store.
	if !e.hasMirrors() {
		return fmt.Errorf(`no mirrors to snapshot in %s

Check storage.mirror_root in config.toml, and that its disk is mounted.

If nothing has been synced yet, run:
  gitback run`, e.cfg.Storage.MirrorRoot)
	}

	archiveFile := filepath.Join(e.cfg.Snapshot.OutputDirectory, domain.SnapshotName(e.now(), partial))
	checksumFile := archiveFile + ".sha256"
	tempFile := archiveFile + tempSuffix

	// Two snapshots in the same second would share a name. Refuse here;
	// writeArchive also creates the file exclusively, for a race after this
	// check.
	if _, err := os.Stat(archiveFile); err == nil {

		errMsg := fmt.Errorf("snapshot already exists: %s", archiveFile)

		e.logger.Emit(
			logging.Events.Snapshot.CollisionDetected,
			logging.WithError(errMsg),
			logging.WithCause(domain.CauseAlreadyExists),
		)

		return errMsg
	}

	// Until the rename below, the snapshot is unfinished. This cleanup is set
	// up before the first byte so that a failure in any step (tar, zstd, the
	// test, the checksum, Ctrl+C) leaves nothing behind.
	published := false
	defer func() {
		if !published {
			_ = os.Remove(tempFile)
			_ = os.Remove(checksumFile)
		}
	}()

	// tar streams into zstd, so the uncompressed tar never exists on disk:
	// the space needed is the archive's size, not that plus a copy of the
	// mirrors.
	e.logger.Emit(logging.Events.Snapshot.ArchiveStarted)

	e.progress.Working("creating archive")

	if err := e.writeArchive(ctx, tempFile); err != nil {
		return err
	}

	archiveSize := fileSize(tempFile)

	e.logger.Emit(
		logging.Events.Snapshot.ArchiveCompleted,
		logging.WithDetails(map[string]any{
			"archive":    archiveFile,
			"size_bytes": archiveSize,
		}))

	// An archive that cannot be read back is not a backup. It is tested
	// before it is checksummed, and before retention deletes older snapshots
	// because this one exists.
	testStarted := time.Now()

	if err := e.testArchive(ctx, tempFile); err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.ArchiveTested,
		logging.WithDuration(time.Since(testStarted)),
		logging.WithDetails(map[string]any{"archive": archiveFile}),
	)

	e.logger.Emit(logging.Events.Snapshot.ChecksumStarted)

	e.progress.Working("generating checksum")

	digest, err := e.sha256(tempFile, filepath.Base(archiveFile), checksumFile)
	if err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.ChecksumCompleted,
		logging.WithDetails(map[string]any{
			"checksum": checksumFile,
			"sha256":   digest,
		}),
	)

	// Publish. The checksum is already in place, so an archive is never seen
	// without one.
	if err := os.Rename(tempFile, archiveFile); err != nil {
		return err
	}

	// From here the snapshot is good and must not be removed, whatever
	// happens next.
	published = true

	// Before retention: older snapshots are only deleted once this one is
	// certain to survive a power cut.
	if err := store.SyncDir(e.cfg.Snapshot.OutputDirectory); err != nil {
		return err
	}

	// A partial snapshot never prunes: deleting good snapshots to make room
	// for an incomplete one would be the wrong trade.
	if partial {
		e.progress.Working("retention skipped (snapshot is partial)")
	} else {
		e.progress.Working("applying retention policy")
		// Logged, not returned: a cleanup problem does not make the new
		// snapshot any less good.
		if err := ApplyRetention(e.cfg, e.logger); err != nil {
			e.logger.Emit(logging.Events.Snapshot.RetentionFailed, logging.WithError(err))
		}
	}

	size := domain.FormatBytes(archiveSize)

	e.progress.Note(archiveFile)

	if partial {
		e.progress.StageFinished(domain.StageSnapshot, fmt.Sprintf(
			"%s · verified · partial, %s failed",
			size, domain.Count(unhealthy, "mirror", "mirrors"),
		))
	} else {
		e.progress.StageFinished(domain.StageSnapshot, size+" · verified")
	}

	e.logger.Emit(
		logging.Events.Snapshot.Summary,
		logging.WithDuration(time.Since(start)),
		logging.WithDetails(map[string]any{
			"archive":    archiveFile,
			"checksum":   checksumFile,
			"size_bytes": archiveSize,
			"sha256":     digest,
			"force_mode": force,
			"partial":    partial,
		}),
	)

	if partial {
		return &domain.PartialError{
			Summary: fmt.Sprintf("partial snapshot created: %s %s failing", domain.Count(unhealthy, "mirror", "mirrors"), domain.Form(unhealthy, "was", "were")),
			Failed:  unhealthy,
		}
	}

	return nil
}

// unhealthyMirrors is the verification failure: how many mirrors failed and
// the message to show. Create uses the count to describe a forced snapshot.
type unhealthyMirrors struct {
	count int
	msg   string
}

func (u *unhealthyMirrors) Error() string { return u.msg }

// verifyDependencies reports a missing tar or zstd.
func (e *Engine) verifyDependencies() error {

	required := []string{"tar", "zstd"}

	for _, binary := range required {

		if _, ok := tools.Lookup(binary); !ok {

			return fmt.Errorf("%s not found in %s", binary, strings.Join(tools.Dirs(), " or "))
		}
	}

	return nil
}

// hasMirrors reports whether there is at least one mirror on disk. An empty
// snapshot is a valid archive, so it would pass its test and then push the
// good ones out.
func (e *Engine) hasMirrors() bool {

	root := os.DirFS(e.cfg.Storage.MirrorRoot)

	repositories, _ := fs.Glob(root, domain.KindRepository.DirName()+"/*/*.git")
	gists, _ := fs.Glob(root, domain.KindGist.DirName()+"/*.git")

	return len(repositories)+len(gists) > 0
}

// verifyMirrors decides whether the mirrors are fit to snapshot. It reads the
// result of the last sync from mirrors.json and returns an *unhealthyMirrors
// error, listing the failed repositories and gists and what to run next, if
// any mirror failed. It does not inspect the mirrors on disk; sync is what
// checks them, and mirrors.json is its record.
//
// A missing mirrors.json means no sync has run, and gets its own message.
// A mirror that was only interrupted does not count as failed, because its
// previous copy is intact (see failedKeys).
func (e *Engine) verifyMirrors() error {

	e.logger.Emit(logging.Events.Snapshot.VerificationStarted)

	data, err := store.LoadMirrors(e.paths.MirrorsStateFile)

	if err != nil {

		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("mirror state file not found: run `gitback sync` first")
		}

		return err
	}

	failedRepos := failedKeys(data.Repositories)
	failedGists := failedKeys(data.Gists)

	if len(failedRepos)+len(failedGists) > 0 {

		var builder strings.Builder

		builder.WriteString("mirror verification failed\n")

		for _, group := range []struct {
			title string
			keys  []string
		}{
			{"Failed repositories:", failedRepos},
			{"Failed gists:", failedGists},
		} {
			if len(group.keys) == 0 {
				continue
			}

			builder.WriteString("\n" + group.title + "\n")
			for _, key := range group.keys {
				fmt.Fprintf(&builder, " - %s\n", key)
			}
		}

		builder.WriteString("\nRun:\n  gitback sync\n")
		builder.WriteString("\nOr create a partial snapshot anyway:\n  gitback snapshot --force")

		return &unhealthyMirrors{count: len(failedRepos) + len(failedGists), msg: builder.String()}
	}

	e.logger.Emit(logging.Events.Snapshot.VerificationPassed)

	return nil
}

// failedKeys lists the repositories whose last sync failed. A mirror that
// was merely interrupted is not failed: its previous copy is intact.
func failedKeys(outcomes []domain.Outcome) []string {
	var keys []string
	for _, o := range outcomes {
		if !o.LastSuccess && o.Cause != domain.CauseCancelled {
			keys = append(keys, o.Key)
		}
	}
	return keys
}

// tarArgs builds the tar arguments for the archive, which tar writes to
// stdout. It contains:
//
//	<mirror_root>/repositories/
//	<mirror_root>/gists/          (only if it exists)
//	mirrors.json                  (the state file)
//
// Only these are named, rather than the whole mirror root minus some
// exclusions, so anything else in that directory (quarantined copies, the
// ownership marker, whatever is added later) stays out of snapshots without
// anyone having to remember to exclude it.
//
// Members are stored relative to the mirror root's parent, so they start
// with the root's own name ("mirrors/repositories/...").
func (e *Engine) tarArgs() ([]string, error) {

	mirrorRoot := e.cfg.Storage.MirrorRoot
	parent := filepath.Dir(mirrorRoot)

	// -cf - is "create, write the archive to stdout". -C changes directory
	// for the names that follow it; the state file below needs its own.
	// -h stores what a symlink points to. Without it, a mirror moved to
	// another disk and linked from here would be stored as a bare link.
	args := []string{"-chf", "-", "-C", parent}

	for _, dir := range []string{
		e.cfg.Mirrors().KindDir(domain.KindRepository),
		e.cfg.Mirrors().KindDir(domain.KindGist),
	} {

		// Lstat, so that a broken symlink (its disk is not mounted) is not
		// taken for a missing directory. tar then fails on it.
		_, err := os.Lstat(dir)

		// Normal: no gists yet, or gist backup is off. Naming a missing
		// directory would make tar fail.
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		// Not "missing" — we can't tell what's there, so don't guess
		// and risk a snapshot that silently lacks data.
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", dir, err)
		}

		member, err := filepath.Rel(parent, dir)
		if err != nil {
			return nil, fmt.Errorf("archive path for %s: %w", dir, err)
		}

		args = append(args, member)
	}

	// The state file records which mirrors were healthy when this snapshot
	// was taken, so a restore can tell.
	args = append(
		args,
		"-C",
		e.paths.StateDir,
		filepath.Base(e.paths.MirrorsStateFile),
	)

	return args, nil
}

// removeLeftovers deletes the temporary files of snapshots that were killed
// partway, with any checksum written for them. No other snapshot can be using
// them: the caller holds the run lock and owns the directory. It is best
// effort, so failures are ignored.
func removeLeftovers(dir string) {

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	for _, entry := range entries {

		name, ok := strings.CutSuffix(entry.Name(), tempSuffix)
		if !ok {
			continue
		}
		if _, _, ours := domain.ParseSnapshotName(name); !ours {
			continue
		}

		archive := filepath.Join(dir, name)
		_ = os.Remove(archive + tempSuffix)

		// Killed between the checksum and the rename.
		if _, err := os.Stat(archive); errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(archive + ".sha256")
		}
	}
}

// writeArchive runs tar and pipes its output into zstd, which writes
// archiveFile. The file is created here, owner-only and never over an
// existing file, so the archive is not readable by other users. It is flushed
// to disk before returning.
//
// Both programs' results matter. If zstd fails, tar then dies on the broken
// pipe, so zstd's error is the real cause and is reported first. If tar
// fails, zstd still finishes a valid but truncated archive, so tar's failure
// must not be lost either.
func (e *Engine) writeArchive(ctx context.Context, archiveFile string) error {

	args, err := e.tarArgs()
	if err != nil {
		return err
	}

	// O_EXCL refuses an existing file. The explicit mode is what makes the
	// archive owner-only: the shell's umask is not applied to it.
	out, err := os.OpenFile(archiveFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()

	pipeRead, pipeWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	defer pipeRead.Close()
	defer pipeWrite.Close()

	var tarOut, zstdOut bytes.Buffer

	tar := exec.CommandContext(ctx, tools.Path("tar"), args...)
	tar.Env = tools.Env()
	tar.Stdout = pipeWrite
	tar.Stderr = &tarOut

	// -T2: two threads. -q: no progress output. -c: write to stdout, which
	// is the archive file. The final "-" reads the archive from stdin.
	zstd := exec.CommandContext(ctx, tools.Path("zstd"), "-T2", "-q", "-c", "-")
	zstd.Env = tools.Env()
	zstd.Stdin = pipeRead
	zstd.Stdout = out
	zstd.Stderr = &zstdOut

	// zstd starts first so a reader is waiting before tar writes.
	if err := zstd.Start(); err != nil {
		return fmt.Errorf("start zstd: %w", err)
	}

	if err := tar.Start(); err != nil {
		// Closing the write end lets zstd see end of input and exit.
		pipeWrite.Close()
		_ = zstd.Wait()
		return fmt.Errorf("start tar: %w", err)
	}

	// The children now hold their own copies of the pipe. Ours must be
	// closed, or zstd would wait forever for end of input.
	pipeWrite.Close()
	pipeRead.Close()

	tarErr := tar.Wait()
	zstdErr := zstd.Wait()

	// After Ctrl+C both programs die with errors of their own. Report the
	// interruption, not those.
	if ctx.Err() != nil {
		return fmt.Errorf("archive interrupted: %w", ctx.Err())
	}

	if zstdErr != nil {
		return store.ExecDiskFull(
			fmt.Errorf("zstd failed: %s", strings.TrimSpace(zstdOut.String())),
			zstdOut.Bytes(),
			filepath.Dir(archiveFile),
		)
	}

	// tar only reads the mirrors, so a full disk cannot be why it failed,
	// unlike zstd above.
	if tarErr != nil {
		return fmt.Errorf("tar failed: %s", strings.TrimSpace(tarOut.String()))
	}

	// Without this a power cut could leave the final name on an empty file.
	if err := out.Sync(); err != nil {
		return fmt.Errorf("sync archive: %w", err)
	}

	return out.Close()
}

// testArchive runs `zstd -t`, which decompresses the archive to nowhere and
// checks every block's checksum. A truncated or corrupt archive fails here,
// not at restore time.
func (e *Engine) testArchive(ctx context.Context, archiveFile string) error {

	zstd := exec.CommandContext(ctx, tools.Path("zstd"), "-t", "-q", archiveFile)
	zstd.Env = tools.Env()

	out, err := zstd.CombinedOutput()
	if err != nil {

		if ctx.Err() != nil {
			return fmt.Errorf("archive test interrupted: %w", ctx.Err())
		}

		return fmt.Errorf("snapshot failed its integrity test: %s", strings.TrimSpace(string(out)))
	}

	return nil
}

// fileSize is the size of path in bytes, or 0 if it cannot be read. It is
// for reporting only, so a failure is not worth failing a snapshot over.
func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// sha256 hashes the file input, writes the digest to the file output in the
// format `sha256sum -c` reads, and returns the digest as hex. The line is
// the digest, two spaces, then name (the archive's final file name, not the
// temporary one being hashed), so the check works when run from the snapshot
// directory. The checksum file is owner-only (0600), like the archive.
func (e *Engine) sha256(input, name, output string) (string, error) {

	file, err := os.Open(input)
	if err != nil {
		return "", err
	}

	defer file.Close()

	hash := sha256.New()

	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}

	digest := fmt.Sprintf("%x", hash.Sum(nil))

	err = store.AtomicWriteFile(output, 0o600, func(w io.Writer) error {
		_, err := fmt.Fprintf(w, "%s  %s\n", digest, name)
		return err
	})
	if err != nil {
		return "", err
	}

	return digest, nil
}
