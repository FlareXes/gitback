// Package app is GitBack's use-case layer: what the program can do,
// independent of how it is asked to do it.
//
// The command-line layer (internal/cli) turns flags into calls on this
// package and turns the results back into terminal output. Everything in
// between happens here: resolving where files live, loading configuration,
// taking the lock, claiming the storage directories, running the engines
// (discovery, mirror, snapshot, health, doctor) and recording what happened
// in the log.
//
// Two rules keep the layers honest:
//
//   - app never prints. Progress events go to the domain.Progress it was
//     opened with; results and errors are returned. Whoever calls app
//     decides how to show them.
//   - app never parses flags or reads os.Args. Everything a command needs
//     arrives as a plain argument.
//
// Typical use:
//
//	a, err := app.Open(home, progress)
//	if err != nil { ... }
//	defer a.Close()
//	err = a.Sync(ctx)
package app
