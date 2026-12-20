package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// AtomicWriteFile replaces the file at path with whatever write produces.
// A reader, or a crash, sees either the whole old file or the whole new
// one, never a partly written file. perm is the mode of the new file.
func AtomicWriteFile(
	path string,
	perm os.FileMode,
	write func(io.Writer) error,
) error {

	dir := filepath.Dir(path)

	// The temporary file goes in the destination's own directory because
	// rename is atomic only within one filesystem; /tmp could be another.
	tmp, err := os.CreateTemp(
		dir,
		".gitback-*",
	)

	if err != nil {
		return fmt.Errorf(
			"create temporary file: %w",
			err,
		)
	}

	tmpPath := tmp.Name()

	// Cleans up after any failure below. After a successful rename the path
	// no longer exists, so this removal does nothing.
	defer os.Remove(tmpPath)

	// CreateTemp always makes the file 0600; set the mode the caller asked
	// for before any data is written into it.
	if err := tmp.Chmod(perm); err != nil {

		tmp.Close()

		return fmt.Errorf(
			"set permissions on temporary file: %w",
			err,
		)
	}

	if err := write(tmp); err != nil {

		tmp.Close()

		return err
	}

	// The data must reach the disk before the rename. Otherwise a power
	// cut could leave the new name pointing at an empty or partial file.
	if err := tmp.Sync(); err != nil {

		tmp.Close()

		return fmt.Errorf(
			"sync temporary file: %w",
			err,
		)
	}

	if err := tmp.Close(); err != nil {

		return fmt.Errorf(
			"close temporary file: %w",
			err,
		)
	}

	if err := os.Rename(
		tmpPath,
		path,
	); err != nil {

		return fmt.Errorf(
			"replace destination file: %w",
			err,
		)
	}

	// A rename is only a change to the directory, so sync the directory too,
	// or a power cut could still bring the old file back.
	dirHandle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf(
			"open parent directory: %w",
			err,
		)
	}

	defer dirHandle.Close()

	if err := dirHandle.Sync(); err != nil {

		return fmt.Errorf(
			"sync parent directory: %w",
			err,
		)
	}

	return nil
}
