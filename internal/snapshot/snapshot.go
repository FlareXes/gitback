// internal/snapshot/snapshot.go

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
	"github.com/flarexes/gitback/internal/filesystem"
	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/runtime"
	"github.com/flarexes/gitback/internal/state"
)

type Engine struct {
	cfg    *config.Config
	layout runtime.Layout
	logger *logging.Logger
}

func New(cfg *config.Config, layout runtime.Layout, logger *logging.Logger) *Engine {
	return &Engine{
		cfg:    cfg,
		layout: layout,
		logger: logger,
	}
}

func (e *Engine) Create(ctx context.Context, force bool) error {

	start := time.Now()

	// Verify dependencies before doing anything.
	if err := e.verifyDependencies(); err != nil {

		return err
	}

	// Verify mirror state
	fmt.Println("[1/5] Verifying mirrors")
	if err := e.verifyMirrors(); err != nil {

		e.logger.Emit(logging.Events.Snapshot.VerificationFailed, logging.WithError(err))

		if !force {
			return err
		}

		e.logger.Emit(
			logging.Events.Snapshot.VerificationFailed,
			logging.WithRemediation("--force enabled; continuing despite verification failure"),
		)
	}

	timestamp := time.Now().
		UTC().
		Format("2006-01-02T15-04-05Z")

	tarFile := filepath.Join(e.cfg.Snapshot.OutputDirectory, timestamp+".tar")
	archiveFile := tarFile + ".zst"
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

	// Create tar archive.
	e.logger.Emit(logging.Events.Snapshot.ArchiveStarted)

	fmt.Println("[2/5] Creating archive")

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

	fmt.Println("[3/5] Compressing archive")

	if err := e.compress(ctx, tarFile); err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.CompressionCompleted,
		logging.WithDetails(map[string]any{
			"archive": archiveFile,
		}),
	)

	// Generate checksum.
	e.logger.Emit(logging.Events.Snapshot.ChecksumStarted)

	fmt.Println("[4/5] Generating checksum")

	if err := e.sha256(archiveFile, checksumFile); err != nil {
		return err
	}

	e.logger.Emit(
		logging.Events.Snapshot.ChecksumCompleted,
		logging.WithDetails(map[string]any{
			"checksum": checksumFile,
		}),
	)

	completed = true

	// Apply retention policy.
	fmt.Println("[5/5] Applying retention policy")
	if err := ApplyRetention(e.cfg, e.logger); err != nil {
		e.logger.Emit(logging.Events.Snapshot.RetentionFailed, logging.WithError(err))
	}

	fmt.Println()
	fmt.Println("Snapshot saved at " + archiveFile)

	e.logger.Emit(
		logging.Events.Snapshot.Summary,
		logging.WithDuration(time.Since(start)),
		logging.WithDetails(map[string]any{
			"archive":    archiveFile,
			"checksum":   checksumFile,
			"force_mode": force,
		}),
	)

	return nil
}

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

	data, err := state.LoadMirrors(e.layout.MirrorsStateFile)

	if err != nil {

		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("mirror state file not found: run `gitback sync` first")
		}

		return err
	}

	var failed []string

	for _, repo := range data.Repositories {

		if !repo.LastSuccess {

			failed = append(
				failed,
				repo.Key,
			)
		}
	}

	if len(failed) > 0 {

		var builder strings.Builder

		builder.WriteString(
			"mirror verification failed\n\n",
		)

		builder.WriteString(
			"Failed repositories:\n",
		)

		for _, repo := range failed {

			fmt.Fprintf(
				&builder,
				" - %s\n",
				repo,
			)
		}

		builder.WriteString(
			"\nRun:\n  gitback sync\n",
		)

		builder.WriteString(
			"\nOr create a snapshot anyway:\n  gitback snapshot --force",
		)

		return fmt.Errorf("%s", builder.String())
	}

	e.logger.Emit(logging.Events.Snapshot.VerificationPassed)

	return nil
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
		e.cfg.RepositoryMirrorRoot(),
		e.cfg.GistMirrorRoot(),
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
		e.layout.StateDir,
		filepath.Base(e.layout.MirrorsStateFile),
	)

	cmd := exec.CommandContext(ctx, "tar", args...)

	out, err := cmd.CombinedOutput()
	if err != nil {

		// A cancelled run is an interruption, not a tar failure.
		if ctx.Err() != nil {
			return fmt.Errorf("tar interrupted: %w", ctx.Err())
		}

		return filesystem.ExecDiskFull(
			fmt.Errorf("tar failed: %s", strings.TrimSpace(string(out))),
			out,
			filepath.Dir(output),
		)
	}

	return nil
}

// Compress a tar archive using zstd.
func (e *Engine) compress(ctx context.Context, tarFile string) error {

	cmd := exec.CommandContext(
		ctx,
		"zstd",
		"-T2",
		tarFile,
	)

	out, err := cmd.CombinedOutput()
	if err != nil {

		if ctx.Err() != nil {
			return fmt.Errorf("zstd interrupted: %w", ctx.Err())
		}

		return filesystem.ExecDiskFull(
			fmt.Errorf("zstd failed: %s", strings.TrimSpace(string(out))),
			out,
			filepath.Dir(tarFile),
		)
	}

	return nil
}

// Generate a SHA-256 checksum for a file.
func (e *Engine) sha256(input string, output string) error {

	file, err := os.Open(input)
	if err != nil {
		return err
	}

	defer file.Close()

	hash := sha256.New()

	if _, err := io.Copy(hash, file); err != nil {
		return err
	}

	sum := fmt.Sprintf(
		"%x  %s\n",
		hash.Sum(nil),
		filepath.Base(input),
	)

	return os.WriteFile(
		output,
		[]byte(sum),
		0600,
	)
}
