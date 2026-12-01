// Package store is where GitBack keeps things on disk: the layout, the files,
// and the rules for touching them safely. If a path or a file format is
// defined anywhere, it is defined here.
//
// Layout. Paths says where each file lives, following the XDG base directory
// rules (config, data and state directories), or everything under one
// directory when --home / GITBACK_HOME is given. MirrorTree says how the
// mirror directory is laid out: repositories/<owner>/<name>.git,
// gists/<id>.git and quarantine/.
//
// Files. Inventory reads and writes the lists of repositories and gists that
// discovery produces and sync consumes. SaveMirrors/LoadMirrors keep
// mirrors.json, the per-repository result of the last sync. All writes go
// through the atomic helpers, so a crash leaves the old file, never half of
// a new one.
//
// Guards. Locker stops two GitBack processes working at once. ClaimOwner
// stamps a mirror or snapshot directory with the config that owns it, so two
// installations cannot share one by mistake. IsDiskFull and FreeBytes
// recognise and describe a full disk.
//
// store knows nothing about GitHub or about git; it moves bytes and paths.
package store
