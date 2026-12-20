// Package mirror keeps a local bare mirror (git clone --mirror) of every
// repository and gist in the inventory.
//
// The flow for one sync is: read the inventory, fan the work out to a pool
// of workers, and for each repository either clone it, update it, or, if
// the existing mirror fails a git fsck, recover it. Recovery never destroys
// the only copy: the damaged mirror is moved to quarantine, a fresh clone is
// made and verified, and only then is the quarantined copy deleted.
//
// Repositories and gists follow the same pipeline (syncAll in pipeline.go,
// one worker pool for both). They differ only in a Kind, which decides the
// inventory file, the directory and what a mirror reports as it is synced.
//
// The result of the run is one domain.Outcome per repository, saved to
// mirrors.json. Mirrors on disk that are no longer in the inventory
// (orphans, for example after a token lost access) are found by the scanners
// in orphans.go and reported by health; they are never deleted.
//
// git credentials are passed through GIT_ASKPASS, never on the command line
// or in the remote URL (git_auth.go).
package mirror
