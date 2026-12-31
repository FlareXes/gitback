// Package snapshot turns the mirrors into one dated archive: a .tar.zst of
// the repositories, the gists and mirrors.json, plus a .sha256 file next to
// it so a restore can prove the archive is intact.
//
// Create runs four steps: verify the mirrors, write the archive (tar piped
// into zstd, so the uncompressed tar never exists on disk), write the
// checksum, then apply the retention policy (delete all but the newest N
// snapshots, when N is set). The archive is written as <name>.tmp and renamed
// when it is whole, tested and checksummed. Unless forced, it refuses
// to snapshot while mirrors are failing, because a snapshot of broken
// mirrors looks like a backup and is not one.
//
// File names carry a UTC timestamp (domain.SnapshotName), so they sort in time
// order on any filesystem. tar and zstd are the system programs, run with a
// context so Ctrl+C stops them.
package snapshot
