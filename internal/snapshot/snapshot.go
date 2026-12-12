package snapshot

import (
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

	tarFile := filepath.Join(e.cfg.Snapshot.OutputDirectory, timestamp+".tar")
	archiveFile := filepath.Join(e.cfg.Snapshot.OutputDirectory, archiveName(timestamp, partial))
	checksumFile := archiveFile + ".sha256"

	// check if tarFile already exists to avoid collision
	if _, err := os.Stat(tarFile); err == nil {

		errMsg := fmt.Errorf("temporary archive already exists: %s", tarFile)

		e.logger.Emit(
			logging.Events.Snapshot.CollisionDetected,
			logging.WithError(errMsg),
			logging.WithCause(domain.CauseAlreadyExists),
		)

		return errMsg
	}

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
		_ = os.Remove(tarFile) // intermediate, always removed
		if !completed {
			_ = os.Remove(archiveFile)
			_ = os.Remove(checksumFile)
		}
	}()

	// Create the intermediate file ourselves, owner-only and refusing to
	// reuse an existing one, so the archive is never readable by others
	// (tar would otherwise follow the process umask) and a file that appeared
	// since the check above is not overwritten.
	if err := createPrivateFile(tarFile); err != nil {
		return err
	}

	// Create tar archive.
	e.logger.Emit(logging.Events.Snapshot.ArchiveStarted)

	e.progress.Working("creating archive")

	if err := e.createTar(ctx, tarFile); err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.ArchiveCompleted,
		logging.WithDetails(map[string]any{
			"archive": tarFile,
		}))

	// Compress archive.
	e.logger.Emit(logging.Events.Snapshot.CompressionStarted)

	e.progress.Working("compressing archive")

	if err := e.compress(ctx, tarFile, archiveFile); err != nil {
		return err
	}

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

	archiveSize := fileSize(archiveFile)

	e.logger.Emit(
		logging.Events.Snapshot.CompressionCompleted,
		logging.WithDetails(map[string]any{
			"archive":    archiveFile,
			"size_bytes": archiveSize,
		}),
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

// Create a tar archive containing:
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
func (e *Engine) createTar(ctx context.Context, output string) error {

	mirrorRoot := e.cfg.Storage.MirrorRoot
	parent := filepath.Dir(mirrorRoot)

	args := []string{"-cf", output, "-C", parent}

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
			return fmt.Errorf("inspect %s: %w", dir, err)
		}

		member, err := filepath.Rel(parent, dir)
		if err != nil {
			return fmt.Errorf("archive path for %s: %w", dir, err)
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

	cmd := exec.CommandContext(ctx, "tar", args...)

	out, err := cmd.CombinedOutput()
	if err != nil {

		// A cancelled run is an interruption, not a tar failure.
		if ctx.Err() != nil {
			return fmt.Errorf("tar interrupted: %w", ctx.Err())
		}

		return store.ExecDiskFull(
			fmt.Errorf("tar failed: %s", strings.TrimSpace(string(out))),
			out,
			filepath.Dir(output),
		)
	}

	return nil
}

// Compress a tar archive using zstd.
// compress turns tarFile into archiveFile. The output is named explicitly
// because a partial snapshot is not simply "<tar>.zst".
func (e *Engine) compress(ctx context.Context, tarFile, archiveFile string) error {

	cmd := exec.CommandContext(
		ctx,
		"zstd",
		"-T2",
		"-o", archiveFile,
		tarFile,
	)

	out, err := cmd.CombinedOutput()
	if err != nil {

		if ctx.Err() != nil {
			return fmt.Errorf("zstd interrupted: %w", ctx.Err())
		}

		return store.ExecDiskFull(
			fmt.Errorf("zstd failed: %s", strings.TrimSpace(string(out))),
			out,
			filepath.Dir(tarFile),
		)
	}

	// zstd copies the input file's mode today; do not depend on that.
	return os.Chmod(archiveFile, 0o600)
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

// createPrivateFile creates path with mode 0600 and fails if it already
// exists.
func createPrivateFile(path string) error {

	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	return f.Close()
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
