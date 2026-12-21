package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Ownership stops two GitBack instances from sharing a storage directory.
// The first instance to use a directory records its identity (the absolute
// path of its config.toml) in a marker file; every later run compares its
// own identity against it and refuses on a mismatch.

// OwnerMarkerName is the file, inside the protected directory, that records
// the owner.
const OwnerMarkerName = ".gitback-owner"

// OwnerConflictError reports a directory that another instance owns, or whose
// marker is unusable (Owner empty).
type OwnerConflictError struct {
	Dir    string
	Marker string
	Owner  string // empty: the marker has no readable owner
	Self   string
}

func (e *OwnerConflictError) Error() string {
	if e.Owner == "" {
		return fmt.Sprintf(
			"%s has an empty ownership marker; delete %s if no other gitback instance uses this directory, then re-run",
			e.Dir, e.Marker,
		)
	}
	return fmt.Sprintf(
		"%s is owned by another gitback instance (config %s, this instance: %s); "+
			"point this instance at a different directory, or delete %s if that instance is retired",
		e.Dir, e.Owner, e.Self, e.Marker,
	)
}

// ClaimOwner records owner as the owner of dir, or verifies it already is.
// A directory owned by someone else returns *OwnerConflictError. The marker is
// created exclusively, so of two instances starting together exactly one
// claims the directory and the other is refused.
func ClaimOwner(dir, owner string) error {
	owner = filepath.Clean(owner)
	marker := filepath.Join(dir, OwnerMarkerName)

	err := createMarker(marker, owner)
	if err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("claim %s: %w", dir, err)
	}

	return verifyMarker(dir, marker, owner)
}

// CheckOwner verifies dir without claiming it. A directory with no marker (or
// that does not exist yet) is fine: nothing owns it.
func CheckOwner(dir, owner string) error {
	marker := filepath.Join(dir, OwnerMarkerName)
	if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return verifyMarker(dir, marker, filepath.Clean(owner))
}

// createMarker writes the marker, failing with os.ErrExist if it is already
// there. O_EXCL makes "create it" and "find it taken" one atomic step. A
// failed write removes the file again, so a full disk never leaves an empty
// marker behind.
func createMarker(marker, owner string) error {
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(owner + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(marker)
	}
	return err
}

// verifyMarker returns nil if the marker names owner, and an
// *OwnerConflictError if it names someone else.
func verifyMarker(dir, marker, owner string) error {
	current, err := readMarker(marker)
	if err != nil {
		return fmt.Errorf("read %s: %w", marker, err)
	}
	if current == owner {
		return nil
	}
	return &OwnerConflictError{Dir: dir, Marker: marker, Owner: current, Self: owner}
}

// readMarker returns the marker's owner. O_EXCL creates the file before its
// content is written, so a marker that reads empty may belong to an instance
// that is still writing it. It is re-read for up to 80 ms before the empty
// answer is believed.
func readMarker(marker string) (string, error) {
	for i := 0; ; i++ {
		b, err := os.ReadFile(marker)
		if err != nil {
			return "", err
		}
		if s := strings.TrimSpace(string(b)); s != "" || i == 4 {
			return s, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}
