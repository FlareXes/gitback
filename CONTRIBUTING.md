# Contributing

Thanks for helping. GitBack is small on purpose; the three principles in the
[README](README.md#principles) (simplicity, transparency, reliability) decide
most questions. Read [ARCHITECTURE.md](ARCHITECTURE.md) first: it explains
where things go and why.

## Build and test

You need Go 1.26 or newer. Some tests run `git`, `tar` or `zstd`; those tests
skip themselves when the program is missing, and `gitback doctor` tells you
what your machine lacks.

```bash
make build        # builds /tmp/gitback/gitback
make test         # go test -race ./...
make test-cover   # coverage summary
make check        # what CI runs: gofmt, go vet, golangci-lint, tests, govulncheck
```

Before you open a pull request, `make check` should be clean (`make vuln`
needs network access). They include `internal/architecture`, which enforces the package
rules. `make lint` needs [golangci-lint](https://golangci-lint.run/welcome/install/)
v2; CI uses the version named in `.github/workflows/ci.yml`.

To try your build without touching your real backups, give it its own home:

```bash
/tmp/gitback/gitback --home /tmp/gitback-dev doctor
```

## How a change should look

- **Small and single-purpose.** A restructure and a behaviour change are two
  commits (see D4 in ARCHITECTURE.md).
- **Say why.** The commit message and the comments explain the reason, not
  the line. Anything a visible output change touches (a message, a file name,
  a log field) is named in the commit message.
- **A test for the bug or behaviour.** Prefer testing a pure function over
  mocking; most of the code is arranged so that is possible.
- **Use the words that exist.** `Repo`, `Kind`, `Key()`, `RelPath()`,
  `Paths`, `Outcome`, `Cause`. See "The words we use" in ARCHITECTURE.md.
  Do not format a repository name, a clone URL or a path by hand.

## Recipes

### Add or change a command

1. Put the behaviour in `internal/app` as a method that takes a context and
   plain arguments, and prints nothing.
2. Add `internal/cli/<name>.go`: read flags, call the method, print the
   result. Register it in `root.go`.
3. If it takes a long time, have the engine report through `domain.Progress`
   rather than printing.

### Add a setting

1. Add the field to the structs in `internal/config/config.go`, with its
   default in `Default` and its rule in `validate.go`.
2. Document it in `internal/config/example.toml`. `TestExampleLoadsAndMatchesDefaults`
   fails if the example and the default disagree.
3. Add a row to the defaults block in the README.

### Add a log event

Open `internal/logging/catalog.go` and follow the rules at the top: events are
declared there, never written inline, and an event has one fixed level and
message. Emit it with `logger.Emit(logging.Events.<Component>.<Name>, ...)`,
and pass the repository with `logging.WithRepo(repo)`. If you change the
meaning of an existing field, bump `schemaVersion` in `logging/types.go` and
add a line to its history.

### Add a package

Choose its level in `layers` in `internal/architecture/architecture_test.go`
(the test fails until you do), and give it a `doc.go` that says what it is for
and what it must not do.

### Add something that touches the disk

Its location belongs in `store.Paths` or `store.MirrorTree`, its writes go
through the atomic helpers in `store`, and its format is read and written by
one function pair in `store`. Do not build a path with `filepath.Join` in an
engine.

## Reporting a problem

Include the output of `gitback doctor` and the relevant log lines (see
"Logs" in the README for how to remove host and user names first).
