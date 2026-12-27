package tools

import (
	"os"
	"path/filepath"
)

// dirs is the list of directories a program may come from, in order. /bin is
// the same folder as /usr/bin on systems that merged them, and where tar
// lives on some that did not.
var dirs = []string{"/usr/bin", "/bin"}

// fallbackDir is used when the program is in none of dirs.
const fallbackDir = "/usr/bin"

// Path is the absolute path to run for name: the first match in the allowed
// directories. If there is none, it is still an absolute path (in
// /usr/bin), so running it fails with "no such file" instead of falling back
// to a PATH search.
func Path(name string) string {

	if path, ok := Lookup(name); ok {
		return path
	}

	return filepath.Join(fallbackDir, name)
}

// Lookup finds name, a regular file with an execute bit, in the allowed
// directories. Symlinks are followed, since /bin/tar is often one.
func Lookup(name string) (string, bool) {

	for _, dir := range dirs {

		path := filepath.Join(dir, name)

		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return path, true
		}
	}

	return "", false
}

// Dirs returns the allowed directories, for messages.
func Dirs() []string {
	return append([]string(nil), dirs...)
}

// SetDirs replaces the allowed directories and returns a function that puts
// the old ones back. It exists for tests, which stand a fake program in a
// temporary directory.
func SetDirs(newDirs ...string) (restore func()) {

	old := dirs
	dirs = newDirs

	return func() { dirs = old }
}
