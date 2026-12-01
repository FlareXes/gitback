// Package snapshot turns the mirrors into one dated archive: a .tar.zst of
// the repositories, the gists and mirrors.json, plus a .sha256 file next to
// it so a restore can prove the archive is intact.
//
// Create runs five steps: verify the mirrors, create the tar archive,
// compress it, write the checksum, then apply the retention policy (delete
// all but the newest N snapshots, when N is set). Unless forced, it refuses
// to snapshot while mirrors are failing, because a snapshot of broken
// mirrors looks like a backup and is not one.
//
// File names carry a UTC timestamp (domain.FileStamp), so they sort in time
// order on any filesystem. tar and zstd are the system programs, run with a
// context so Ctrl+C stops them.
package snapshot
