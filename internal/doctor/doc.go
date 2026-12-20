// Package doctor checks that GitBack can work here: the operating system,
// that git, tar and zstd are installed, that the config, token and
// directories are sound, and that GitHub accepts the token (including how
// soon it expires).
//
// It is built for a half-working installation. A missing or invalid config
// is reported as a failed check rather than an error, so one run shows
// everything that is wrong. It needs no valid configuration to start.
//
// It only reads, with one exception: to prove that today's log file can be
// written it opens it for appending, which creates an empty file if there is
// none yet. The package creates no directories and writes no config, token or
// state, because a check that repairs what it tests would hide the fault. (The
// app layer opens the log before calling it, and that creates the log
// directory.)
package doctor
