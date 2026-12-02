# GitBack

A command-line backup utility for GitHub repositories and gists. GitBack keeps your GitHub data mirrored locally and creates compressed snapshots, designed for scheduled, unattended operation e.g. cron, systemd or CI.

**Your backups don't depend on GitBack.** Mirrors are standard bare git repositories, and snapshots are plain `tar.zst` files. If GitBack disappears, `git`, `tar` and `zstd` are all you need to get your data back. See [Restoring without GitBack](#restoring-without-gitback).

## Getting Started

### Installation

```bash
go install github.com/flarexes/gitback/cmd/gitback@latest
```

Or download a [prebuilt binary](https://github.com/FlareXes/gitback/releases).

**Required:**
- Linux. Other operating systems are not supported; building the program for one stops with an error that says so.
- `git`
- `tar`
- `zstd`

### First Run

```bash
gitback init
gitback doctor
gitback run
gitback health
```

The `init` command sets up authentication and creates the config file, `doctor` validates that the environment is ready to back up, `run` performs the full backup workflow (discover → sync → snapshot), and `health` reports the current state of the backups.

## Authentication

GitBack needs a GitHub Personal Access Token. You have two options:

### Token from File (Default)

Best for: local machines, interactive setup

```bash
gitback init
```

GitBack will prompt for your token (what you type is not shown) and save it to `github.token` in its state directory (by default `~/.local/share/gitback/state/`, mode 0600). See [Where your data lives](#where-your-data-lives).

**Token requirements:**
- **Fine-Grained PAT (recommended):** All repositories, `Contents: Read-only`, `Metadata: Read-only`
- **Classic PAT:** `repo` scope. This is broader than GitBack needs, because it also allows writing to every repository you can access.

GitBack only ever reads, so give it read access only. The token is checked against GitHub before anything is saved, and the saved file is replaced atomically with mode 0600 even if an older file had looser permissions.

**How the token reaches git.** GitBack hands the token to `git` through `GIT_ASKPASS` and runs every `git` command with your own git configuration switched off (`GIT_CONFIG_GLOBAL` and `GIT_CONFIG_SYSTEM` point at `/dev/null`) and with `GIT_CONFIG_*`, `GIT_DIR`, `GIT_SSH*` and similar variables removed. A global credential helper therefore never sees the token (and cannot save it to disk), and a global `url.<base>.insteadOf` rule cannot redirect a clone. Git is limited to the `https` transport. Proxy and certificate variables (`HTTPS_PROXY`, `GIT_SSL_CAINFO`) are kept.

### Token from Environment (CI/CD, automation)

Best for: non-interactive environments, shared servers

```bash
export GITBACK_TOKEN="ghp_your_token_here"
gitback init --use-env-token
gitback run
```

The token is read from the environment every run and never written to disk. This is useful in CI/CD pipelines or when you want to manage the token yourself.

**For systems with credential managers:**

```bash
export GITBACK_TOKEN=$(secret-tool lookup service github)
gitback init --use-env-token
```

## Commands

| Command            | What it does                                                                                                          |
| ------------------ | --------------------------------------------------------------------------------------------------------------------- |
| `gitback init`     | Set up authentication and create the config file. `--force` re-initializes an existing install.                       |
| `gitback doctor`   | Check the OS, required binaries, config, token, GitHub authentication, directories and log access.                    |
| `gitback discover` | Query GitHub and save the repository and gist lists to inventory files.                                               |
| `gitback sync`     | Clone or update mirrors, check their integrity, retry on transient failure.                                           |
| `gitback snapshot` | Create a compressed archive of the current mirrors, with a checksum.                                                  |
| `gitback run`      | The full workflow: discover → sync → snapshot.                                                                        |
| `gitback health`   | Report repository and gist status, quarantine, orphaned mirrors, snapshots, disk space, warnings and recommendations. |

`gitback snapshot` refuses to run if any repository or gist mirror's last sync failed. Run `gitback sync` again, or use `gitback snapshot --force` to archive anyway. A snapshot made that way is **partial**: it is named `<timestamp>.partial.tar.zst`, and it never triggers retention (see [Snapshots](#snapshots)). `gitback run` does the same on its own when some mirrors fail.

Only one GitBack run can happen at a time. A second run is refused while the first holds the lock. `Ctrl+C` or `SIGTERM` stops a run cleanly: finished work is saved, and unfinished work is retried on the next run.

## Configuration

`gitback init` writes `config.toml` to GitBack's config directory (by default `~/.config/gitback/`). A missing config file is an error. GitBack never runs on silent defaults.

The annotated reference with every setting is `gitback config example`.

These are the defaults. A setting GitBack does not recognise (a typo, or a setting under the wrong `[table]`) is an error, not something silently ignored, so a misspelt `prune` can never leave you thinking it is on:

```toml
[github]
backup_gists = true                           # Include gists (true/false)

[storage]
mirror_root = "/home/user/.local/share/gitback/mirrors"

[snapshot]
output_directory = "/home/user/.local/share/gitback/snapshots"
retention = 0                                 # 0 = keep all, N = keep N newest

[sync]
workers = 3                                   # Parallel clone/update jobs
retry_attempts = 3                            # Retries on transient failure
git_timeout_minutes = 120                     # Kill a git command that runs longer than this
prune = false                                 # true = mirrors also delete branches/tags deleted on GitHub

[health]
minimum_free_disk_percent = 20

[logging]
retention_days = 30                           # Prune logs older than N days (0 = keep forever)
min_keep = 10                                 # Always keep N newest log files
```

## Scheduling

### Exit status

A scheduler can alert on the exit status of `gitback`:

| Status | Meaning |
| ------ | ------- |
| `0` | Everything worked. |
| `1` | The command could not do its job: bad config, no token, a failed check in `doctor`, a full disk, a lock held by another run. |
| `2` | The command ran to the end, but not everything is well: `sync` or `run` finished with some mirrors failed, `snapshot --force` made a partial snapshot, or `health` reported a warning or critical status. |

Status `2` means your data is mostly safe: failed mirrors keep their last good copy, and a partial snapshot never deletes older ones. `gitback health` says which mirrors failed and why. With systemd, `SuccessExitStatus=2` makes a degraded run count as success if you would rather alert on `health` yourself.

### Cron

```bash
# Daily at 2 AM
0 2 * * * /usr/local/bin/gitback run
```

Cron has no access to your shell environment. If you use `--use-env-token`, set `GITBACK_TOKEN` in the crontab itself.

### Systemd

User units use your own `~`, so the paths in this README apply unchanged.

Save as `/etc/systemd/system/gitback.service`:

```ini
[Unit]
Description=GitBack Backup
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/gitback run

# Only needed with --use-env-token (file contains: GITBACK_TOKEN=ghp_...):
# EnvironmentFile=%h/.config/gitback/token.env
```

Save as `/etc/systemd/system/gitback.timer`:

```ini
[Unit]
Description=GitBack Daily Backup

[Timer]
OnCalendar=*-*-* 02:00:00
Persistent=true

[Install]
WantedBy=timers.target
```

Enable and start:

```bash
sudo systemctl enable --now gitback.timer
sudo systemctl status gitback.timer

# Run even when you're not logged in:
loginctl enable-linger "$USER"
```

If you prefer system-wide units, add `User=` to the service, or `~` will resolve to root's home.

## Where Your Data Lives

GitBack follows the [XDG Base Directory](https://specifications.freedesktop.org/basedir-spec/latest/) layout. These are the defaults, which is where everything goes if you set none of the `XDG_*` variables:

```text
~/.config/gitback/                  # $XDG_CONFIG_HOME/gitback
└── config.toml

~/.local/share/gitback/             # $XDG_DATA_HOME/gitback
├── mirrors/                        # = [storage] mirror_root
│   ├── repositories/               # bare mirrors: <owner>/<name>.git
│   ├── gists/                      # bare mirrors of gists: <id>.git
│   └── quarantine/                 # corrupt mirrors, kept until replaced (never auto-deleted)
├── snapshots/                      # = [snapshot] output_directory
└── state/
    ├── github.token                # saved token (absent with --use-env-token)
    ├── mirrors.json                # per-repo result of the last sync, keyed `owner/name` or `gist/<id>`
    ├── repositories.txt            # inventory from the last discovery
    ├── gists.txt                   # inventory from the last discovery
    ├── gitback.lock                # run lock
    └── tmp/

~/.local/state/gitback/             # $XDG_STATE_HOME/gitback
└── gitback-YYYY-MM-DD-weekday.log  # one JSON-lines file per day
```

`mirrors/` and `snapshots/` follow your `[storage]` and `[snapshot]` settings. `quarantine/` is always inside `mirror_root`. An `XDG_*` variable that is empty or not an absolute path is ignored, as the specification says.

### Keeping a separate copy

To run a second, fully separate GitBack (say, a development copy next to your real backups), give it its own home:

```bash
gitback --home ~/gitback-dev init
GITBACK_HOME=~/gitback-dev gitback run     # same thing, from the environment
```

Everything (config, token, state, mirrors, snapshots, logs and the lock) then lives directly under that one directory. GitBack refuses a home that overlaps its default directories, so two instances can never share state.

## Snapshots

Each snapshot is named after its UTC creation time:

```text
2026-09-05T14-32-10Z.tar.zst
2026-09-05T14-32-10Z.tar.zst.sha256
```

The archive contains the whole mirror directory `(repos + gists)` plus `mirrors.json`. Quarantine is not included. Snapshot files are readable by their owner only (mode `0600`). Before the checksum is written, GitBack runs `zstd -t` on the archive, and a snapshot that fails that test is deleted and reported as a failure. The `.sha256` file is in standard `sha256sum` format. When `retention` is greater than 0, older *complete* snapshots beyond that number are deleted after a new complete one succeeds. Partial snapshots do not count toward the number and never delete anything; one is removed only after a newer complete snapshot exists. A string of failing runs therefore cannot push your last good snapshots out.

## Restoring without GitBack

```bash
# 1. Verify the archive
sha256sum -c 2026-09-05T14-32-10Z.tar.zst.sha256

# 2. Extract everything (or name a path to extract part of it)
zstd -dc 2026-09-05T14-32-10Z.tar.zst | tar -xf -

# 3. Use a mirror like any git repository
git clone mirrors/repositories/<owner>/<repo>.git my-working-copy
```

The archive also holds `mirrors.json` at its top level. You can extract a single repository by passing its path to `tar -x`. A live mirror (not a snapshot) can be cloned directly with `git clone`.

## Logs

Every operation writes one JSON object per line to `~/.local/state/gitback/gitback-YYYY-MM-DD-weekday.log` (or under `$XDG_STATE_HOME`, or `--home`). Files rotate daily in local time and are pruned according to `[logging]`.

| Field                           | Meaning                                                        |
| ------------------------------- | -------------------------------------------------------------- |
| `schema_version`                | Log format version (currently `2`; see `internal/logging/types.go` for what changed)  |
| `ts`                            | Local time, RFC 3339 with offset                               |
| `level`                         | `INFO`, `WARN`, `ERROR`, `CRITICAL`                            |
| `run_id`                        | Short ID shared by every line of one run                       |
| `host`, `user`                  | Machine and account that ran it                                |
| `component`, `event`, `message` | What happened (`event` is `component.code`)                    |
| `repo`                          | The repository (`owner/name`) or gist (`gist/<id>`) concerned (if any) |
| `duration_ms`                   | How long it took (if relevant)                                 |
| `cause`                         | Stable failure category: `auth_failure`, `network_error`, etc. | 
| `error`                         | Raw underlying error text                                      |
| `remediation`                   | How to fix it                                                  |
| `details`                       | Event-specific structured data                                 |

Filter on `cause`, not on `error`. The `error` text can change between versions.

```bash
# Follow today's log
tail -f ~/.local/state/gitback/gitback-*.log | jq

# All problems
jq 'select(.level=="ERROR" or .level=="CRITICAL")' ~/.local/state/gitback/gitback-*.log

# Everything from one run
jq 'select(.run_id=="a1b2c3d4")' ~/.local/state/gitback/gitback-*.log

# Only authentication failures
jq 'select(.cause=="auth_failure")' ~/.local/state/gitback/gitback-*.log
```

Logs contain repository names, hostnames and usernames. Remove them before sharing logs with anyone, including AI tools.

### Analyzing logs with AI

For large or confusing failures, you can give the logs to an AI assistant. For privacy-conscious users, we suggest [Lumo by Proton](https://lumo.proton.me/), Proton's privacy-focused AI assistant.

Send whole file or only the lines that matter, from one run:

```bash
# 1. Find the run you care about (the latest problems)
jq -r 'select(.level=="ERROR" or .level=="CRITICAL") | [.ts,.run_id,.event] | @tsv' \
  ~/.local/state/gitback/gitback-*.log | tail

# 2. Export that run's warnings and errors, without host and user
jq -c 'select(.run_id=="a1b2c3d4" and .level!="INFO") | del(.host,.user)' \
  ~/.local/state/gitback/gitback-*.log > gitback-issue.jsonl
```

Paste or upload logs and ask something like: 
- *"Explain these GitBack log entries and what I should fix first."*
- *"Why fshare repo failed to recover from quarantine?"*.

## Troubleshooting

Start with `gitback doctor`, then `gitback health`, then the logs. Every warning or error line has a `remediation` field.

| Symptom                                                      | Meaning and fix                                                                                                                                                                                                                               |
| ------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `cause: lock_held`                                           | Another GitBack run is in progress. Wait for it to finish. A crashed run never leaves a stale lock.                                                                                                                                           |
| `cause: cancelled`, or `health` reports *interrupted* mirrors | A run was stopped (Ctrl+C, SIGTERM). This is not a failure. Run `gitback sync` again.                                                                                                                                                         |
| `cause: auth_failure`                                        | The token is invalid, expired or missing a scope. See [Authentication](#authentication).                                                                                                                                                      |
| `cause: timeout`                                             | One git command ran longer than `git_timeout_minutes` and was stopped. A stalled connection is stopped sooner. Run `gitback sync` again; raise the setting only for very large repositories.                                                  |
| `cause: network_error`                                       | git could not reach GitHub (DNS, connection, certificate). Transient errors are retried. Check the network, proxy and certificate settings.                                                                                                   |
| `cause: not_found` or `permission_denied`                    | GitHub says the repository is gone or the token may not read it. Not retried. Run `gitback discover` and check the token's repository access.                                                                                                 |
| `config.toml has settings GitBack does not recognise`        | A typo or a setting under the wrong `[table]`. The message names the setting; compare with the defaults in [Configuration](#configuration).                                                                                                   |
| Snapshot refused: mirror verification failed                 | Some mirrors failed their last sync. Run `gitback sync`, or use `gitback snapshot --force` (makes a `.partial` snapshot).                                                                                                                      |
| Mirrors in `quarantine/`                                     | GitBack found a corrupt mirror, moved it aside and re-cloned it. The quarantined copy is deleted only after the replacement is verified. GitBack never deletes quarantine otherwise.                                                          |
| `health` lists *orphaned* mirrors                            | These mirrors exist on disk but the latest discovery no longer lists them. They may be deleted, renamed, or no longer visible to your token. They are kept as backups but no longer updated. Review them yourself. GitBack won't remove them. |

## Security

How GitBack handles your token and your data, what it does not protect against, and how to report a problem is in [SECURITY.md](SECURITY.md).

## Principles

- **Simplicity**: the smallest design that fully solves the problem.
- **Transparency**: every log line says what happened, when, why, and how to fix it.
- **Reliability**: it's a backup tool, so it fails loudly instead of quietly.

## Contributing

Issues and pull requests are welcome. Keep to the three principles above. When in doubt, choose the simpler design.

New to the code? Read [ARCHITECTURE.md](ARCHITECTURE.md) for how it is organised and why, and [CONTRIBUTING.md](CONTRIBUTING.md) for how to build, test and propose a change.

## License

BSD 3-Clause "New" or "Revised" License. See [LICENSE](LICENSE).
