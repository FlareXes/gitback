// Package domain holds GitBack's core vocabulary: the plain types and rules
// that every other package agrees on. It does no I/O, no logging and
// imports nothing from this module, so it can be read (and tested) on its own.
//
// Start with Repo. A Repo is "one thing GitBack backs up": a GitHub
// repository or a gist. Everything derived from that identity — its short
// name for humans (Key), the URL git clones from (CloneURL) and where its
// mirror lives on disk (RelPath) — is computed by methods on Repo. Nothing
// else in the program parses a clone URL or builds a mirror path by hand.
package domain
