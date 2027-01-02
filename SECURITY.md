# Security

GitBack holds a GitHub token that can read all your repositories, and it
keeps full copies of them. This page says what it does to protect both, and
what it does not do.

## Reporting a problem

Please report a vulnerability privately rather than in a public issue: use
GitHub's "Report a vulnerability" button on the repository's Security tab.
Include the version (`gitback version`), what you did and what you saw. If
that button is not there, open an issue that asks for a private channel and
leave the details out of it.

## What GitBack does

**The token**
- A saved token lives in the state directory, written atomically with mode
  `0600` (owner only), also when it replaces an older, looser file. With
  `--use-env-token` it is never written to disk.
- The token is checked against GitHub before anything is saved.
- It reaches `git` through `GIT_ASKPASS`, never in a URL or an argument, so
  it does not show up in the process list or in git's error output. A small
  helper script in the state directory reads it from the environment of the
  `git` process. It is removed when git is done, and any left by a killed run
  are removed at the next sync.
- The helper gives the token to `https://github.com` and
  `https://gist.github.com` only. Any other server or proxy that asks for a
  password gets an empty one.
- Typing the token at the prompt does not echo it.
- Fine-grained, read-only tokens are recommended. GitBack never writes to
  GitHub.

**Running git**
- Every `git` command runs with your own git configuration switched off
  (`GIT_CONFIG_GLOBAL`, `GIT_CONFIG_SYSTEM` and `HOME` point at `/dev/null`).
  Of your environment it gets only the proxy variables and `SSL_CERT_FILE`,
  `SSL_CERT_DIR`, `GIT_SSL_CAINFO` and `GIT_SSL_CAPATH`. A global
  credential helper never sees the token, and an `insteadOf` rule cannot send
  a clone somewhere else.
- A mirror is always updated from the address on GitHub, not from the one in
  its own `config`. If that file redirects the address, or holds any `http.*`
  setting (proxies and certificates), the mirror is not updated. Hooks inside a
  mirror never run.
- Before a mirror is checked or updated, GitBack asks git which repository it is
  using. If a mirror is damaged and git would use a repository in a folder above
  it, such as your home directory, the mirror is replaced and that repository is
  left alone.
- Only the `https` transport is allowed. Clone URLs must be exactly
  `https://github.com/<owner>/<name>.git` or `https://gist.github.com/<id>.git`,
  and owner and name are restricted to characters that cannot climb out of the
  mirror directory. Options end before the URL (`--`).
- A git connection that stops moving data is stopped after two minutes, and
  each page of the repository and gist listing has a one-minute limit, so a
  hung connection cannot hold the run lock forever. There is no overall limit
  on a git command unless you set `git_timeout_minutes`.
- Integrity checks (`git fsck`) run with the same isolation. A check that
  could not run is reported as "unverifiable" and never causes a mirror to be
  moved aside.

**Your files**
- Mirrors are not pruned by default (`prune = false`), and a corrupt mirror is
  quarantined, not deleted, until its replacement is verified.
- Snapshots are mode `0600`, tested with `zstd -t` before they count, and a
  partial snapshot never deletes older ones.
- The run lock lives in the owner-only state directory, not in `/tmp`.
- `config.toml` is read strictly: an unknown setting, or a value of the wrong
  type, is an error.
- Exit status `2` tells a scheduler that a run was degraded without being
  broken.

## What GitBack does not do

- **It does not encrypt anything.** Mirrors and snapshots hold your private
  code in the clear. Keep them on an encrypted disk, or encrypt snapshots
  before copying them off the machine.
- **Same-user processes can read the token.** It is in the environment of the
  `git` process while it runs and in the token file. Anything running as your
  user can read both. GitBack protects against other users and against
  misconfigured git, not against malware running as you.
- **Not pruning does not protect against a force-push.** With `prune = false`
  GitBack keeps branches and tags that were deleted upstream, but `git fetch`
  still moves a branch to whatever upstream now says. History that was
  overwritten upstream is overwritten in the mirror too. Keep several
  snapshots (`retention`) if you need to go back in time.
- **It does not verify that GitHub is GitHub beyond TLS.** The system's
  certificate store decides what is trusted, and proxy variables are honoured.
  If your network inspects TLS, install its CA certificate in the system store.
  Otherwise set both `SSL_CERT_FILE` (for the GitHub API) and `GIT_SSL_CAINFO`
  (for `git`); a CA set in your own git configuration is not used.
- **It does not protect mirrors that others can write to.** The checks above
  catch a changed connection, but `git` still obeys other settings
  in a mirror's `config`, and a few of those run a program. On a shared disk,
  make sure only your user can write to the mirrors.
- **Linux only.** Other systems are not supported or tested.

## Supply chain

CI runs `go vet`, `golangci-lint`, the tests with the race detector and
`govulncheck`. Dependabot proposes updates to Go modules and workflow actions.
Release binaries are built by GitHub Actions from the tagged commit with
`-trimpath` and without cgo. Each comes with a signed build attestation and a
`sha256sum`-format checksum file, and published releases are immutable. The
attestation is also attached to the release as `gitback-<version>.intoto.jsonl`;
add `--bundle` with that file to `gh attestation verify` to check against it.
Verify a download with either:

```bash
gh attestation verify gitback-linux-amd64 --repo FlareXes/gitback
sha256sum -c --ignore-missing gitback-<version>-checksums.txt
```

The container image at `ghcr.io/flarexes/gitback` is built by GitHub Actions
from the same tag, for amd64 and arm64, and carries a signed build attestation
too. It runs as a non-root user and holds only GitBack, `git`, `tar` and `zstd`.
Its data lives in a mounted volume, `/data`; the image itself holds no token and
no backups. Verify it with:

```bash
gh attestation verify oci://ghcr.io/flarexes/gitback:<version> --repo FlareXes/gitback
```