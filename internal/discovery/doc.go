// Package discovery asks GitHub which repositories and gists the token's
// account owns and writes the answer to the inventory files. That is its
// whole job: it never clones anything.
//
// Repositories and gists are fetched by one paging loop (discoverKind) with
// a small fetcher for each kind, so a fix to paging or error handling is
// made once. Every URL GitHub returns is checked with
// domain.ParseCloneURL before it is written, so the inventory only ever
// holds URLs GitBack would be willing to clone.
//
// Discovery needs the network; sync does not. Keeping them apart means a
// GitHub outage cannot stop a sync of what is already known.
package discovery
