<div align="center">

# GitBack

**Mirror every GitHub repository and gist you own. Snapshot them. Sleep well.**

[![CI](https://github.com/FlareXes/gitback/actions/workflows/ci.yml/badge.svg)](https://github.com/FlareXes/gitback/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/FlareXes/gitback)](https://github.com/FlareXes/gitback/releases)
[![Go](https://img.shields.io/badge/go-1.26%2B-00ADD8)](go.mod)
[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue)](LICENSE)
[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/FlareXes/gitback)

</div>

GitBack keeps a local, verified copy of your GitHub account: every repository and, optionally, every gist. Set it up once under cron or a systemd timer and forget about it until you need it.

> [!NOTE]
> **GitBack is in beta.** Breaking changes can land in any release until v1.0.0. Check the release notes before upgrading.

> [!TIP]
> **Your backups don't depend on GitBack.** Mirrors are ordinary bare git repositories and snapshots are plain `tar.zst` files. If GitBack disappeared tomorrow, `git`, `tar` and `zstd` would be all you need.

- **Safe by default.** Nothing is deleted unless you ask, corrupt mirrors are set aside rather than destroyed, and every snapshot is tested before it counts.
- **Built to run unattended.** One command, no overlapping runs, a clean stop on `Ctrl+C`, and exit codes your scheduler can alert on.
- **Careful with your token.** Read-only access is enough, and it never appears in a URL or process list.

## Quick start

You need Linux, git, tar and zstd, or use [Docker](#docker).

```bash
# Install (Go 1.26+), or download a binary from the releases page
go install github.com/flarexes/gitback/cmd/gitback@latest

gitback init      # paste a GitHub token and create the config
gitback doctor    # check that this machine is ready
gitback run       # discover → sync → snapshot
gitback health    # see how your backups are doing
```

Every command prints the same layout, with one block per stage and a closing line that carries the verdict and the exit status:

```text
gitback 0.7.0 · run                        2026-12-05 10:02 +01:00
│
├─ Discover
│    75 repositories · 3 gists                                1.8s
│
├─ Sync
│    + owner/new-tool  cloned
│    x owner/big-repo  git ran out of time
│      error  git timed out after 3m0s
│      fix    raise sync.git_timeout_minutes, or set it to 0 for no limit
│    78 mirrors · 1 cloned · 76 unchanged · 1 failed           3m 04s
│
├─ Snapshot
│    /home/you/.local/share/gitback/snapshots/2026-12-05T10-02-11Z.partial.tar.zst
│    211.0 MiB · verified · partial, 1 mirror failed          4.0s
│
╰─ PARTIAL  1 mirror failed; run `gitback health` for details  3m 11s · exit 2
```

Only mirrors that changed or failed get a line; add `--verbose` to see every one. Colour is used on a terminal and never when `NO_COLOR` is set.

GitBack only reads from GitHub, so give its token read access only:

- **Fine-grained token (recommended):** all repositories, `Contents: Read-only` and `Metadata: Read-only`.
- **Classic token:** the `repo` scope. It is broader than needed, because it also allows writing.

For CI and automation, use `GITBACK_TOKEN` with `gitback init --use-env-token`. The token is then never written to disk.

## How it works

```mermaid
flowchart LR
    GH[(GitHub)] --> D["<b>discover</b><br/>list your repos<br/>and gists"]
    D --> S["<b>sync</b><br/>clone or update<br/>every mirror,<br/>check integrity"]
    S --> N["<b>snapshot</b><br/>one verified<br/>tar.zst archive"]
```

Each step is also a command of its own. One failed repository never stops the others: it keeps its last good copy and is retried on the next run.

| Command | What it does |
| --- | --- |
| `gitback init` | Set up authentication and create the config. `--force` replaces the token and keeps your config. |
| `gitback doctor` | Check the machine, config, token and directories. |
| `gitback discover` | List the repositories and gists you own. |
| `gitback sync` | Clone or update mirrors and check their integrity. |
| `gitback snapshot` | Archive the mirrors into a verified `tar.zst`. |
| `gitback run` | All of the above, in order. |
| `gitback health` | Report on mirrors, snapshots, disk space and warnings. `--json` for machines. |
| `gitback config example` | Print the annotated reference configuration. |

> [!IMPORTANT]
> For real backups, always use `gitback run`. The separate commands are for testing and repairs, and each one trusts what the last one left behind. `gitback sync` does not know about repositories created since the last `discover`. `gitback snapshot` stores the mirrors as they are, however old, and then deletes the oldest snapshots beyond `keep_last`, so outdated snapshots can push out good ones.

### Exit status

| Status | Meaning |
| :---: | --- |
| `0` | Everything worked. |
| `1` | The command could not do its job (bad config, no token, a failed `doctor` check, a full disk). |
| `2` | It finished, but something is wrong: some mirrors failed, a partial snapshot was made, or `health` reported a warning. Your data is mostly safe; `gitback health` says what failed. |

## Configuration

`gitback init` writes `~/.config/gitback/config.toml` with every setting explained in comments: what it does, the values it accepts and its default. These are the ones most people change; `gitback config example` prints a longer reference.

```toml
[github]
backup_gists = true        # also back up gists
affiliation = ["owner"]    # whose repos: "owner", "collaborator", "organization_member"

[snapshot]
keep_last = 0              # 0 = keep every snapshot, N = keep the N newest

[sync]
workers = 3                # parallel clone/update jobs
prune = false              # true = also delete branches and tags deleted on GitHub
git_timeout_minutes = 0    # kill a git command after this long; 0 = no limit

[health]
max_sync_age_hours = 48      # `health` warns if the last sync is older than this; 0 = off
max_snapshot_age_hours = 48  # same for the newest complete snapshot; 0 = off
```

An unrecognised setting is an error, so a typo can never be silently ignored.

> [!NOTE]
> `prune = false` keeps anything deleted on GitHub, but it does not protect against a force-push: history overwritten upstream is overwritten in the mirror too. Keep several snapshots if you need to go back in time.

## Scheduling

```cron
# Every day at 02:00
0 2 * * * /usr/local/bin/gitback run
```

<details>
<summary><b>systemd timer</b></summary>

<br>

`~/.config/systemd/user/gitback.service`:

```ini
[Unit]
Description=GitBack Backup
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/gitback run
```

`~/.config/systemd/user/gitback.timer`:

```ini
[Unit]
Description=GitBack Daily Backup

[Timer]
OnCalendar=*-*-* 02:00:00
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
systemctl --user enable --now gitback.timer
loginctl enable-linger "$USER"     # run even when you are logged out
```

Add `SuccessExitStatus=2` to the service if a run with some failed mirrors should not count as a failure.

</details>


## Docker

The image is small (Alpine with `git`, `tar` and `zstd`), runs as a non-root user and keeps everything under one volume, `/data`: the config, mirrors, snapshots, state and logs. Pin a version tag for anything unattended; GitBack is in beta and changes between releases.

```bash
mkdir -p ~/gitback
alias gitback='docker run --rm -it --user "$(id -u):$(id -g)" -v ~/gitback:/data ghcr.io/flarexes/gitback'

gitback init      # paste a GitHub token and create the config
gitback run       # discover → sync → snapshot
gitback health
```

Create `~/gitback` yourself before the first run. If it does not exist, Docker creates it owned by root, and GitBack fails with permission denied. To repair a folder that is already root-owned: `sudo chown -R "$(id -u):$(id -g)" ~/gitback`.

Everything is now in `~/gitback` on the host. Edit `~/gitback/config.toml` with your own editor; inside the container the paths are always `/data/...`. `--user` makes the files yours instead of those of UID 10001.

To schedule it, call the same command from cron, without `-it`:

```cron
0 2 * * * docker run --rm --user 1000:1000 -v /home/you/gitback:/data ghcr.io/flarexes/gitback:0.8.0 run
```

The image runs one command and exits. Scheduling stays with the host's cron or systemd timer, as above.

To build the image yourself, run `docker build -t ghcr.io/flarexes/gitback .` in a checkout; the commands above then use your build.

## Your data

GitBack follows the [XDG](https://specifications.freedesktop.org/basedir-spec/latest/) layout:

| Where | What |
| --- | --- |
| `~/.config/gitback/` | `config.toml` |
| `~/.local/share/gitback/mirrors/` | The bare mirrors (`repositories/`, `gists/`, and `quarantine/` for corrupt ones) |
| `~/.local/share/gitback/snapshots/` | `<time>.tar.zst` archives, each with a `.sha256` file |
| `~/.local/share/gitback/state/` | Saved token, last sync results, run lock |
| `~/.local/state/gitback/` | One JSON-lines log file per day |

`--home <dir>` (or `GITBACK_HOME`) keeps a whole separate installation under one directory.

> [!WARNING]
> Mirrors and snapshots are **not encrypted**. They hold your private code in the clear. Keep them on an encrypted disk, or encrypt snapshots before copying them off the machine.

### Restoring without GitBack

```bash
sha256sum -c 2026-09-05T14-32-10Z.tar.zst.sha256      # verify
zstd -dc 2026-09-05T14-32-10Z.tar.zst | tar -xf -     # extract
git clone mirrors/repositories/<owner>/<repo>.git my-copy
```

If the default branch was renamed on GitHub after the first backup (`master` to `main`, say), the clone opens the old branch: you see old files, or none if `prune = true`. Nothing is lost. Switch to the new branch:

```bash
git -C my-copy branch -r          # list the branches
git -C my-copy checkout main
```

## Troubleshooting

Start with `gitback doctor`, then `gitback health`, then the log. Every warning and error line carries a `cause` and a `remediation`, so this works well:

```bash
jq 'select(.level=="ERROR" or .level=="CRITICAL")' ~/.local/state/gitback/gitback-*.log
```

> [!CAUTION]
> Logs contain repository names, hostnames and usernames. Remove them before sharing a log with anyone, including AI tools.

## FAQ

**Why aren't my backups encrypted?**

GitBack's job is to keep a copy of your GitHub account if you lose access to it. Encrypting the snapshots alone protects little while the mirrors beside them are plain, and encrypting the mirrors would be a redesign. Encryption matters where data leaves the machine, so use an encrypted disk locally and encrypt before anything goes offsite. [The full reasoning](https://github.com/FlareXes/gitback/wiki/Why-GitBack-does-not-encrypt-your-backups).

**How do I get an offsite copy?**

Point your cloud provider's sync client, or a tool like `rclone`, at the snapshot directory. GitBack writes the files and exits; it does not upload them, because that would add queue state and a write credential to a tool that runs once and stops. [Why, and how to wire it up](https://github.com/FlareXes/gitback/wiki/Why-GitBack-has-no-native-cloud-upload).

**Can GitBack run a command or send a notification when it finishes?**

Not today. Wrap `gitback run` in a script and act on its exit status. Hooks are something I'm thinking about, but nothing is decided. [Where that stands](https://github.com/FlareXes/gitback/wiki/Why-GitBack-has-no-hooks-or-plugins-yet).

## Principles
 
- **Simplicity.** The smallest design that fully solves the problem.
- **Transparency.** Every log line says what happened, when, why, and how to fix it.
- **Reliability.** It is a backup tool, so it fails loudly instead of quietly.
 
## Security
 
How GitBack handles your token and data, what it deliberately does not do, and how to report a vulnerability are in [SECURITY.md](SECURITY.md).
 
## Contributing
 
Issues and pull requests are welcome. When in doubt, choose the simpler design. New to the code? [ARCHITECTURE.md](ARCHITECTURE.md) explains how it is organised and why, and [CONTRIBUTING.md](CONTRIBUTING.md) covers building, testing and proposing a change.
 
## License
 
BSD 3-Clause "New" or "Revised" License. See [LICENSE](LICENSE).
