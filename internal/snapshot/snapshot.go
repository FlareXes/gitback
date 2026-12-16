package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/domain"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/store"
)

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

func New(cfg *config.Config, paths store.Paths, logger *logging.Logger, progress domain.Progress) *Engine {
	return &Engine{
		cfg:      cfg,
		paths:    paths,
		logger:   logger,
		now:      time.Now,
		progress: progress,
	}
}

func (e *Engine) Create(ctx context.Context, force bool) error {

	start := time.Now()

	e.progress.StageStarted(domain.StageSnapshot)

	// Verify dependencies before doing anything.
	if err := e.verifyDependencies(); err != nil {

		return err
	}

	// partial is true when some mirrors are failing and --force went ahead
	// anyway. Such a snapshot is still worth having (the failing mirrors keep
	// their last good copy), but it is named differently and never triggers
	// retention, so it cannot push good snapshots out.
	partial := false

	// Verify mirror state
	e.progress.Working("verifying mirrors")
	unhealthy := 0
	if err := e.verifyMirrors(); err != nil {

		e.logger.Emit(logging.Events.Snapshot.VerificationFailed, logging.WithError(err))

		if !force {
			return err
		}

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

	timestamp := domain.FileStamp(e.now())

	archiveFile := filepath.Join(e.cfg.Snapshot.OutputDirectory, archiveName(timestamp, partial))
	checksumFile := archiveFile + ".sha256"

	// check if archiveFile already exists to avoid collision
	if _, err := os.Stat(archiveFile); err == nil {

		errMsg := fmt.Errorf("snapshot already exists: %s", archiveFile)

		e.logger.Emit(
			logging.Events.Snapshot.CollisionDetected,
			logging.WithError(errMsg),
			logging.WithCause(domain.CauseAlreadyExists),
		)

		return errMsg
	}

	// Everything written from here on is partial until the checksum is
	// done. Registered before the first byte is written so a failure in
	// ANY step (tar, zstd, checksum, Ctrl+C) leaves nothing behind. This
	// matters most when the disk is full.
	completed := false
	defer func() {
		if !completed {
			_ = os.Remove(archiveFile)
			_ = os.Remove(checksumFile)
		}
	}()

	// tar streams into zstd, which writes the archive: the uncompressed tar
	// never exists on disk, so the space needed is the archive's own size,
	// not that plus a full copy of the mirrors.
	e.logger.Emit(logging.Events.Snapshot.ArchiveStarted)

	e.progress.Working("creating archive")

	if err := e.writeArchive(ctx, archiveFile); err != nil {
		return err
	}

	archiveSize := fileSize(archiveFile)

	e.logger.Emit(
		logging.Events.Snapshot.ArchiveCompleted,
		logging.WithDetails(map[string]any{
			"archive":    archiveFile,
			"size_bytes": archiveSize,
		}))

	// A snapshot is only a backup if it can be read back. Test the
	// compressed file before it is checksummed and before retention can
	// delete older snapshots on the strength of it.
	testStarted := time.Now()

	if err := e.testArchive(ctx, archiveFile); err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.ArchiveTested,
		logging.WithDuration(time.Since(testStarted)),
		logging.WithDetails(map[string]any{"archive": archiveFile}),
	)

	// Generate checksum.
	e.logger.Emit(logging.Events.Snapshot.ChecksumStarted)

	e.progress.Working("generating checksum")

	digest, err := e.sha256(archiveFile, checksumFile)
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

	completed = true

	// Apply retention policy. A partial snapshot never prunes: deleting
	// good snapshots to make room for an incomplete one is the wrong trade.
	if partial {
		e.progress.Working("retention skipped (snapshot is partial)")
	} else {
		e.progress.Working("applying retention policy")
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

// verifyDependencies checks if required system dependencies are available.
func (e *Engine) verifyDependencies() error {

	required := []string{"tar", "zstd"}

	for _, binary := range required {

		if _, err := exec.LookPath(binary); err != nil {

			return fmt.Errorf("%s not found in PATH", binary)
		}
	}

	return nil
}

// verifyMirrors checks the health of all mirrored repositories.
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

// tarArgs builds the tar command line for an archive, written to stdout,
// containing:
//
//	<mirror_root>/repositories/
//	<mirror_root>/gists/          (only if it exists)
//
//	state/mirrors.json
//
// This is an include list on purpose. Anything else under mirror_root
// (quarantined copies, the ownership marker, whatever a future version
// adds) stays out of snapshots without anyone having to remember to
// exclude it. Member paths keep the "<mirror_root name>/..." prefix.
func (e *Engine) tarArgs() ([]string, error) {

	mirrorRoot := e.cfg.Storage.MirrorRoot
	parent := filepath.Dir(mirrorRoot)

	args := []string{"-cf", "-", "-C", parent}

	for _, dir := range []string{
		e.cfg.Mirrors().KindDir(domain.KindRepository),
		e.cfg.Mirrors().KindDir(domain.KindGist),
	} {

		_, err := os.Stat(dir)

		// Normal: no gists yet, or gist backup is off.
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

	// Add mirror state file.
	args = append(
		args,
		"-C",
		e.paths.StateDir,
		filepath.Base(e.paths.MirrorsStateFile),
	)

	return args, nil
}

// writeArchive writes the snapshot to archiveFile: tar's output goes straight
// into zstd's input through a pipe, and zstd writes the file. The file is
// created here, owner-only and refusing to reuse an existing one, so the
// archive is never readable by others (the process umask does not apply) and
// one that appeared since the collision check is not overwritten.
//
// If either program fails the archive is not usable. When zstd fails, tar then
// dies on the closed pipe, so zstd's error is the cause and is the one
// reported. When tar fails, zstd happily finishes a valid but truncated
// archive, so tar's failure must not be missed.
func (e *Engine) writeArchive(ctx context.Context, archiveFile string) error {

	args, err := e.tarArgs()
	if err != nil {
		return err
	}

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

	tar := exec.CommandContext(ctx, "tar", args...)
	tar.Stdout = pipeWrite
	tar.Stderr = &tarOut

	zstd := exec.CommandContext(ctx, "zstd", "-T2", "-q", "-c", "-")
	zstd.Stdin = pipeRead
	zstd.Stdout = out
	zstd.Stderr = &zstdOut

	if err := zstd.Start(); err != nil {
		return fmt.Errorf("start zstd: %w", err)
	}

	if err := tar.Start(); err != nil {
		// Closing the write end lets zstd see end of input and exit.
		pipeWrite.Close()
		_ = zstd.Wait()
		return fmt.Errorf("start tar: %w", err)
	}

	// The children hold their own ends. Ours must go, or zstd would never
	// see the end of tar's output.
	pipeWrite.Close()
	pipeRead.Close()

	tarErr := tar.Wait()
	zstdErr := zstd.Wait()

	// A cancelled run is an interruption, not a tool failure.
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

	// tar only reads the mirrors, so a full disk cannot be why it failed.
	if tarErr != nil {
		return fmt.Errorf("tar failed: %s", strings.TrimSpace(tarOut.String()))
	}

	return nil
}

// testArchive runs `zstd -t` on the finished archive, which decompresses it
// to nowhere and checks every block's checksum. A truncated or corrupt
// archive is an error here rather than a surprise at restore time.
func (e *Engine) testArchive(ctx context.Context, archiveFile string) error {

	out, err := exec.CommandContext(ctx, "zstd", "-t", "-q", archiveFile).CombinedOutput()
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

// sha256 writes a SHA-256 checksum file for input (in the format
// `sha256sum -c` reads) and returns the digest as hex.
func (e *Engine) sha256(input string, output string) (string, error) {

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

	line := fmt.Sprintf("%s  %s\n", digest, filepath.Base(input))

	if err := os.WriteFile(output, []byte(line), 0600); err != nil {
		return "", err
	}

	return digest, nil
}
