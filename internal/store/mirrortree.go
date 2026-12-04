package store

import (
	"path/filepath"

	"github.com/flarexes/gitback/internal/domain"
)

// quarantineDirName is the directory, directly under the mirror root, that
// holds mirrors set aside because they failed validation.
const quarantineDirName = "quarantine"

// MirrorTree is the directory tree where mirrors live, rooted at the
// user-configured mirror_root. Every path inside it is computed here, so
// the live tree and the quarantine tree cannot drift apart:
//
//	<Root>/repositories/<owner>/<name>.git   live mirrors (KindRepository)
//	<Root>/gists/<id>.git                    live mirrors (KindGist)
//	<Root>/quarantine/...                    same shape, for mirrors set aside
//	<Root>/.gitback-owner                    ownership marker
//
// Invariant: Root is not "all mirrors". Only the per-kind directories
// (KindDir) are. Everything that scans Root (orphan detection, health) and
// the snapshot archive must read those and nothing else, or quarantined
// copies would be mistaken for live mirrors.
//
// Quarantine sits inside Root, not beside it, because quarantining is a
// rename, which only works within one filesystem, and a location derived
// from Root's parent would depend on guessing what that parent is.
type MirrorTree struct {
	Root string
}

// KindDir is the directory holding every live mirror of one kind.
func (t MirrorTree) KindDir(kind domain.Kind) string {
	return filepath.Join(t.Root, kind.DirName())
}

// Live is the path of repo's live mirror.
func (t MirrorTree) Live(repo domain.Repo) string {
	return filepath.Join(t.Root, repo.RelPath())
}

// QuarantineDir is the root of the quarantine tree.
func (t MirrorTree) QuarantineDir() string {
	return filepath.Join(t.Root, quarantineDirName)
}

// Quarantined is where repo's mirror goes when it is set aside. A repeat
// quarantine adds a timestamp suffix to this path (see the mirror package).
func (t MirrorTree) Quarantined(repo domain.Repo) string {
	return filepath.Join(t.QuarantineDir(), repo.RelPath())
}
