package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// AtomicWriteFile replaces the file at path with whatever write produces,
// so that a reader, or a crash at any point, sees either the whole old file
// or the whole new one, never a partly written file. perm is the mode of the
// new file. GitBack writes every piece of state this way (inventories,
// mirrors.json, fsck.json, the token).
//
// It works in four steps:
//
//  1. Create a temporary file in the same directory as path.
//  2. Call write to fill it, then flush it to disk.
//  3. Rename it over path. A rename replaces the destination in one step.
//  4. Flush the directory so the rename itself survives a power cut.
//
// If write or any step fails, the temporary file is removed and the old file
// is untouched. An error from write is returned unchanged in meaning, wrapped
// with the path.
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

	return SyncDir(dir)
}

// SyncDir flushes a directory to disk. A rename is only a change to the
// directory, so without this a power cut could still undo it.
func SyncDir(dir string) error {

	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf(
			"open directory: %w",
			err,
		)
	}

	defer handle.Close()

	if err := handle.Sync(); err != nil {

		return fmt.Errorf(
			"sync directory: %w",
			err,
		)
	}

	return nil
}
