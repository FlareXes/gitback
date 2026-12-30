// Package tools says where the external programs GitBack runs (git, tar and
// zstd) are. It looks in a short list of system directories and never at
// PATH, so a program placed earlier on PATH, in the current directory or in a
// folder another user can write to is never run in its place. sudo does the
// same with its secure_path.
//
// The price is that a program installed somewhere else (/usr/local/bin, a
// Nix profile) is not found. doctor says so.
package tools
