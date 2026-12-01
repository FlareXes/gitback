// Package doctor checks that GitBack can work here: the operating system,
// that git, tar and zstd are installed, that the config, token and
// directories are sound, and that GitHub accepts the token (including how
// soon it expires).
//
// It is built for a half-working installation. A missing or invalid config
// is reported as a failed check rather than an error, so one run shows
// everything that is wrong. It needs no valid configuration to start and
// changes nothing on disk.
package doctor
