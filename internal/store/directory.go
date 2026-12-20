package store

import (
	"errors"
	"fmt"
	"os"
)

const (
	// DefaultDirectoryMode is owner-only: what GitBack stores (mirrors of
	// private code, a token, logs) is not meant for other local users.
	DefaultDirectoryMode os.FileMode = 0700
)

// CreateDirectory makes sure path is a directory, creating it and any
// missing parents with DefaultDirectoryMode, and reports whether it had to
// create it. It is safe to call when the directory already exists.
//
// It fails if path exists but is a file, and with a clearer message when the
// cause is a permission problem. Every error names the path. Callers use
// `created` to log the first run differently from later ones.
func CreateDirectory(path string) (created bool, err error) {

	info, err := os.Stat(path)

	switch {

	case err == nil:

		if !info.IsDir() {

			return false, fmt.Errorf(
				"%q exists but is not a directory",
				path,
			)
		}

		return false, nil

	case errors.Is(err, os.ErrNotExist):

		if err := os.MkdirAll(path, DefaultDirectoryMode); err != nil {

			// The usual cause is a parent directory the user cannot write
			// to, which the plain error does not hint at.
			if errors.Is(err, os.ErrPermission) {

				return false, fmt.Errorf(
					"cannot create directory %q: permission denied (check parent directory permissions and ownership)",
					path,
				)
			}

			return false, fmt.Errorf(
				"create directory %q: %w",
				path,
				err,
			)
		}

		return true, nil

	default:

		return false, fmt.Errorf(
			"access directory %q: %w",
			path,
			err,
		)
	}
}
