// Package domain defines the words GitBack uses: what a repository is, how
// its identity is written down, what a result looks like, and how times are
// printed. It is the bottom layer; it imports nothing else of ours, so every
// other package can depend on it safely.
//
// Identity. One type, Repo, stands for both a repository and a gist. It has
// a Kind, an Owner and a Name, and it alone knows its three spellings:
//
//	Key()      "alice/utils" or "gist/<id>"  names it in logs and state files
//	CloneURL() the https URL git clones from
//	RelPath()  where its mirror sits under the mirror root
//
// Nothing else builds these strings, so a name cannot be spelled two ways in
// two places. ParseCloneURL and FromRelPath are the only ways in from text,
// and they refuse anything that is not exactly a GitHub repository or gist.
//
// Time. GitBack computes in UTC and shows people local time with its UTC
// offset: Wall for log lines and state files (a SIEM can parse the offset),
// FileStamp for file names (UTC, sorts correctly, safe on every filesystem),
// HumanDate for messages.
//
// Snapshot names. SnapshotName and ParseSnapshotName write and read the file
// name of a snapshot, so that every package agrees on what is one.
//
// Results and progress. Outcome is the per-repository result of a sync, with
// a Cause from a small fixed list so machines can group failures. Progress takes
// the typed Events (a stage started, a mirror cloned or failed) through which
// long operations tell the terminal what they are doing without printing
// themselves.
package domain
