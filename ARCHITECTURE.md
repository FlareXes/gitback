# Architecture

How GitBack is organised, and why. Read this before your first change; it
should take ten minutes. For what the tool does for a user, see the
[README](README.md).

## What GitBack is

GitBack makes local backups of a GitHub account. It does it in three steps
that can each be run alone:

1. **discover**: ask GitHub which repositories and gists the token's account
   owns (`[github] affiliation` widens this), and save the list (the
   *inventory*).
2. **sync**: keep a bare `git clone --mirror` of everything in the inventory
   up to date, recovering any that turn out to be corrupt.
3. **snapshot**: pack the mirrors into one dated, checksummed `tar.zst`.

`gitback run` does all three in order. Two more commands look rather than
act: `health` reports how the backups are doing, and `doctor` checks that
the machine and the setup are able to run them.

## The shape of the code

Packages form layers. A package may import only from a layer **below** it.

```text
  6   cmd/gitback        main(): starts the command line
  5   cli                flags and everything printed to the terminal
  4   app                use-cases: Open, Run, Discover, Sync, Snapshot,
                         Health, Doctor, Init
  3   discovery  mirror  snapshot  health  doctor      the engines
  2   config             settings (config.toml)
  1   store   logging   ghauth    disk, log, GitHub
  0   domain  version    words and rules; imports nothing of ours
```

| Package     | Job                                                                            |
| ----------- | ------------------------------------------------------------------------------ |
| `domain`    | What a repository is (`Repo`), what a result is (`Outcome`, `Cause`), how times print, the `Progress` type. |
| `store`     | Every path and file format on disk, locking, ownership marker, atomic writes.  |
| `logging`   | The JSON-lines log and its catalog of events.                                  |
| `ghauth`    | Building the GitHub client; token checks and expiry; auth error messages.      |
| `config`    | Load, validate and write `config.toml`; the annotated example.                 |
| `discovery` | Ask GitHub what exists; write the inventory.                                   |
| `mirror`    | Clone, update, verify, quarantine and recover mirrors.                         |
| `snapshot`  | Build, compress and checksum the archive; apply retention.                     |
| `health`    | Compute the health report. Returns data only.                                  |
| `doctor`    | Check the environment and setup. Returns data only.                            |
| `app`       | Wire the above into the operations the program offers.                         |
| `cli`       | Parse flags, call `app`, print.                                                |

Each package's `doc.go` says the same thing in more detail, and says what the
package must **not** do.

### The rules

1. **Imports go down.** One narrow exception: `health` reuses the orphan
   scanner from `mirror`.
2. **The command line talks to `app`.** `cli` does not import the engines,
   `config`, `store` or `logging` (it may use the shared types in `domain`). If a command needs behaviour, put it in
   `app` (or an engine) and let `cli` ask for it.
3. **Only `cli` prints.** Libraries return data and errors. When a long
   operation has something to tell the person (`[3/5] Compressing archive`),
   it calls the `domain.Progress` it was given; `cli` decides that means
   "print a line".
4. **Outside libraries stay in their wrapper.** `cobra` in `cli`, `viper` in
   `config`, `go-github` in `ghauth` and `discovery`. Replacing one then
   touches a few files you can name.
5. **Every package has one `doc.go`**, and a level in the table above.

These are not conventions to remember; `internal/architecture` is a test that
fails when one is broken. Run `go test ./internal/architecture`. If a rule
is genuinely wrong, change the rule and this file in the same commit and say
why.

## One run, end to end

`gitback run`:

1. `cli` (`run.go`) reads `--home` and calls `app.Open`.
2. `app.Open` resolves where files live (`store.Resolve`), creates the
   directories, loads `config.toml`, and opens the log.
3. `cli` wraps the work in a context that Ctrl+C or SIGTERM cancels. A second
   signal ends the process at once.
4. `app.Run` takes the lock (`store.Locker`), then claims the mirror and
   snapshot directories for this installation (`store.ClaimOwner`), so two
   setups cannot write into the same place by accident.
5. **discover**: `discovery.Client` pages through GitHub, validates each URL
   with `domain.ParseCloneURL`, and writes `repositories.txt` and `gists.txt`
   (`store.WriteInventory`).
6. **sync**: `mirror.Engine` reads both inventories (`store.ReadInventory`)
   before doing any work, runs one pool of workers over repositories then
   gists, and records one `domain.Outcome` per repository in `mirrors.json`
   (`store.SaveMirrors`). A missing inventory is an error. It also keeps
   `fsck.json`, the time each mirror last passed `git fsck`, kept to the
   repos the inventory lists.
7. **snapshot**: `snapshot.Engine` verifies the mirrors, then tars,
   compresses, checksums and prunes.
8. Every step logs started / completed / failed / interrupted through
   `logging`, and every failure goes through `app.fail`, which also
   recognises a full disk.
9. Back in `cli`, the error (if any) becomes a message and an exit code.

## The words we use

Pick the word that is already here before inventing another.

**`domain.Repo`** is the one type for "a thing we mirror", whether it is a
repository or a gist. It has a `Kind` (`repository` or `gist`), an `Owner`
and a `Name`. It is the only place that knows its spellings:

| Method        | Repository `alice/utils`                  | Gist `abc123`                   |
| ------------- | ----------------------------------------- | ------------------------------- |
| `Key()`       | `alice/utils`                             | `gist/abc123`                   |
| `CloneURL()`  | `https://github.com/alice/utils.git`      | `https://gist.github.com/abc123.git` |
| `RelPath()`   | `repositories/alice/utils.git`            | `gists/abc123.git`              |

`Key()` is what appears in the log's `repo` field and in `mirrors.json`.
Never build one of these strings by hand. `ParseCloneURL` and `FromRelPath`
are the only ways from text back to a `Repo`, and they refuse anything that
is not exactly a GitHub repository or gist (wrong host, credentials in the
URL, extra path segments).

**`Kind`** is how repositories and gists share code. Where the two differ
(which inventory file, which directory, the word in a message) the
difference is a `Kind`, not a second copy of the function. If you find
yourself writing `...Gist` next to `...Repository`, add a `Kind` parameter
instead.

**`Paths`** (in `store`) is where each file lives. **`MirrorTree`** is the
layout inside `mirror_root`. **`Inventory(kind)`** is the inventory file for
a kind. Paths are computed in these three places and nowhere else.

**`Outcome`** is the result of syncing one repository; `Cause` is a short,
fixed list of failure categories (`auth_failure`, `disk_full`, `cancelled`,
...) so a machine can group failures without reading error text.

## Time

GitBack computes in UTC and shows people local time with its offset.

| Where                                   | Form                         | Function              |
| --------------------------------------- | ---------------------------- | --------------------- |
| File names (snapshots)                  | UTC, `2026-09-05T14-32-10Z`  | `domain.SnapshotName` |
| Log lines, `mirrors.json`, JSON reports | local, RFC 3339 with offset  | `domain.Wall`         |
| Messages for people                     | local date                   | `domain.HumanDate`    |

The offset is what lets a SIEM convert to any zone. Use these functions;
do not call `time.Format` with a layout of your own for something that is
stored or shown. Engines take a `now` function so tests can pin the clock.

## Where data lives

See [Where your data lives](README.md#where-your-data-lives) in the README.
The default layout follows XDG; `--home DIR` or `GITBACK_HOME` puts everything
under one directory. `store/paths.go` is the single definition.

## Decisions

Short records of choices that are easy to ask about later.

| #   | Decision | Why |
| --- | -------- | --- |
| D1  | Follow XDG for config, data, state and logs. | Standard places people already know and back up; `--home` covers the rest. |
| D2  | One `Repo` type with a `Kind`, not separate repository and gist types. | The two differ in a few strings, not in behaviour; two types meant two copies of every function. |
| D3  | UTC inside, local time with offset at the edges (table above). | Sortable, unambiguous file names; output a SIEM can parse and convert. |
| D4  | Restructure first, behaviour and safety fixes after, in separate commits. | A reviewer can check a restructure for "nothing changed" and a fix for "this changed". |
| D5  | The log's `repo` field and `mirrors.json` names are `Key()`: `owner/name`, `gist/<id>`. Log `schema_version` went 1 → 2. | The old last-segment name made two owners' same-named repositories indistinguishable. |
| D6  | Keep `viper` for config, confined to `config`. | Replacing it is a separate decision; confinement keeps that option cheap. |
| D7  | The lock file lives in `state/` (changed in phase 2; it began in `$TMPDIR`). | `$TMPDIR` is shared: another local user could pre-create, redirect or hold the lock. `state/` is owner-only. |
| D8  | `state/` sits inside the data directory. | Matches where it has always been; one directory to back up. |
| D9  | The example config lives in `config`, embedded and tested. | It is documentation of `config`'s settings; a test keeps it in step with the defaults. |
| D10 | Engines take `*config.Config` rather than per-engine option structs. | Option structs would copy config fields into a second set of structs: the duplication this layout removes. The layering test already keeps `config` below `app`. |
| D11 | Mirrors are not pruned by default; `prune = true` opts in. | A mirror that follows upstream deletions quietly loses the very branches a backup exists to keep. It does not protect against a force-push, which `remote update` still follows; see SECURITY.md. |
| D12 | Exit status is 0 ok, 1 error, 2 partial. `domain.PartialError` carries "ran to the end, not everything worked". | A scheduler can tell "degraded" from "broken". Only `cli` and `main` turn the error into a status. |
| D13 | Snapshots are `<stamp>.tar.zst` (complete) or `<stamp>.partial.tar.zst`; retention counts and deletes by complete snapshots only. A file with any other name is not a snapshot (`domain.ParseSnapshotName`) and is never deleted. | A string of failing runs must not push the last good snapshot out of retention. |
| D14 | Corrupt and unverifiable are different verdicts from `git fsck` (`ErrMirrorCorrupt`, `ErrMirrorUnverifiable`). Only the first quarantines. | A machine problem (permissions, memory, a missing binary) says nothing about the mirror and must never move good data aside. |
| D15 | Every git command runs with the user's git configuration off and an allow-list environment (`isolatedGitEnv`), https only. | A global credential helper or `insteadOf` rule would otherwise see the token or redirect a clone. |
| D16 | Timeouts are errors of their own (`ErrGitTimeout`, `errPageTimeout`) and do not wrap `context.DeadlineExceeded`. | `domain.IsCancelled` treats a deadline as "interrupted, not a failure"; a hung repository is a failure. |
| D17 | A failed git command becomes a `gitError` with git's message and a `Cause` only when the message makes the category certain; failures that cannot heal are not retried. | "Exit status 128" told nobody anything, and a revoked token was retried with backoff. Unrecognised failures stay unclassified: never guess. |
| D18 | Unknown settings in `config.toml` are an error. | A typo that leaves a default in force fails silently, which is the worst failure for a backup tool. |
| D19 | Linux only, stated in the README and not enforced in code. | flock and statfs differ elsewhere. Nothing tries to support other systems, and a build for one fails on its own; a special file to explain that was not worth having. |
| D20 | Hidden token entry uses `golang.org/x/term` (`ReadPassword`), the same call everyone else uses. | Go's standard library has no equivalent of Python's `getpass`; `x/term` is maintained by the Go team and works on every platform. A first version hand-wrote the terminal calls to avoid a dependency; that was more code to own for no benefit. |
| D21 | A missing inventory is an error (`mirror.ErrNoInventory`); an empty one is a warning. Both inventories are read before any syncing. | Discovery always writes the file, so a missing one means discover never ran. Treating it as "zero repos, success" exited 0 and overwrote `mirrors.json` with nothing. |
| D22 | `health` checks freshness: `[health] max_sync_age_hours` and `max_snapshot_age_hours` against the last sync and the newest complete snapshot, the latter by the stamp in its name. | Every other check reports what the last run did. Only the clock can show that nothing has run since. |
| D23 | Discovery always sends `affiliation`, default `["owner"]`. | GitHub's default adds collaborator and organization repositories to "yours", which is more than a person expects a backup of their account to contain. |
| D24 | `[sync] fsck_interval_days` (default 0 = every sync) with `state/fsck.json`. The record only holds "passed at T"; a failed check or update, or a fresh clone, deletes the entry. | fsck reads every object of every mirror on every run. Skipping is opt-in, and any doubt about a mirror brings its check forward. |
| D25 | One worker pool for repositories and gists, repositories queued first. | Two sequential pools left workers idle while the slowest repository ran. |
| D26 | A sync counts mirrors as cloned, updated or unchanged. "Unchanged" means a fingerprint of every ref is identical before and after `git remote update`; if either fingerprint cannot be taken the mirror counts as updated. | Parsing git's progress text is brittle and varies by version. Refs are the data. A count that overstates activity is safer than one that hides a change. |
| D27 | Each run logs `run.started` (command, version) before taking the lock. | A refused attempt, and the build that made any entry, should be findable in the log. |
| D28 | Libraries report `domain.Event`s (stage started or finished, mirror cloned, updated or failed), not text. One renderer in `cli`, the rail, draws every command. | Text from a library cannot say that a mirror failed, with what cause, or that a stage ended, so no layout could be built on it. With events, how output looks lives in one file. |
| D29 | When stdout is a terminal the rail shows the error once. When it is a pipe or file, `main` also writes it to stderr. | The rail's closing line already says it; repeating it on a terminal is noise. Cron setups that discard stdout still need the error on stderr. |
| D30 | `mirrors.json` always lists every repo of the inventory. After an interrupted run, repos the pool never reached are recorded as cancelled, a cancelled repo with no mirror on disk is recorded as failed, and `sync_completed_at` keeps the finish time of the last sync that ran to the end. | A run cut short used to save only the repos it touched and stamp itself complete, so `health` and `snapshot` saw a healthy backup of two repos out of five hundred. "Interrupted" only means "not broken" when a mirror exists. |
| D31 | A part of the backup `health` could not inspect (unreadable directory, disk usage, state file or time) raises the status to `warning`. | The exit status is what a scheduler alerts on. It used to stay 0 exactly when health was blind. |
| D32 | A repo listed twice, by discovery or by an edited inventory, is used once (`domain.Dedupe`). | Two workers on one mirror directory would fight over its staging directory. |
| D33 | `mirror.New` returns an error when there is no token, like `discovery.New`; `sync` logs it as `sync.failed`. | The error used to be dropped, and every repo then failed on authentication one by one. Only the absence of a token is checked: expiry is known only from a GitHub response, and `sync` makes no API call. |
| D34 | After the first Ctrl+C or SIGTERM the signal handler is released, so a second one kills the process. Askpass scripts left by a killed run are deleted when the next sync starts. | git can take seconds to die, and the second press used to be swallowed meanwhile. A killed run cannot remove its own scripts; they hold no secret. |
| D35 | Settings come from `config.toml` only. The environment supplies `GITBACK_HOME` and `GITBACK_TOKEN` (and the standard XDG variables); viper's `AutomaticEnv` is not used. | An undocumented `SYNC.WORKERS`-style override is a second source of truth for a backup tool. |
| D36 | After the inventory is read, `fsck.json` drops every mirror the inventory does not list. An unreadable inventory drops nothing. | Entries for repos deleted upstream, renamed, or no longer backed up (gists off) stayed forever. |
| D37 | A snapshot is written by piping `tar` into `zstd`, which writes the `.tar.zst`; no uncompressed `.tar` is made. `tar` failing fails the snapshot even if `zstd` finishes. The `compression_*` log events are gone; `archive_completed` carries the size. | Git packs are already compressed, so the intermediate tar was about as big as the final archive and a snapshot needed twice its size in free space. |
| D38 | `git fsck` runs with the rules in `formatRules` turned into warnings (`fsck.<rule>=warn`), as far as `git help -c` says the installed git knows them. The list is fixed in the code. | Old tools wrote objects that break these rules, and a fresh clone brings them back, so the mirror was re-cloned and quarantined on every run. Git's full list also holds rules about local damage, which must keep failing. |
| D39 | Only `init` creates the mirror and snapshot directories. Every other command that opens the installation stops if one is missing. | Creating it when its disk is not mounted starts a second backup on the disk underneath, without the history the first one has. |
| D40 | `init` never changes an existing `config.toml`; `init --force` only replaces the token. Deleting the file is how to get the defaults back. | `init --force` is the advice for an expired token. It used to reset every setting, which could move the backup to another disk or drop repositories from it without a word. |
