package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
	"github.com/flarexes/gitback/internal/domain"
)

// homeFlag is the value of the global --home flag; see store.Resolve.
var homeFlag string

// verboseFlag is the global --verbose flag: show every mirror, not only the
// ones that changed or failed.
var verboseFlag bool

// withApp opens the installation (paths, configuration, directories, log),
// runs fn with it, and closes it again, even if fn fails. progress receives
// the lines the installation reports while it is open, including warnings
// from Open itself. If the installation cannot be opened, fn is not called
// and Open's error is returned.
func withApp(progress domain.Progress, fn func(a *app.App) error) error {
	a, err := app.Open(homeFlag, progress)
	if err != nil {
		return err
	}
	defer a.Close()

	return fn(a)
}

// workflow is the shared body of run, discover, sync and snapshot. It opens
// the installation, prints the rail's header, runs op with a context that
// Ctrl+C or SIGTERM cancels (see runCancelable), and prints the closing
// verdict line. In between, the engines report progress and the rail draws it
// as a block per stage.
//
// command is the name in the header, okText the closing words on success, and
// op the one call into internal/app. The error from op is returned, marked as
// already shown, so main sets the exit status without printing it twice.
func workflow(command, okText string, op func(ctx context.Context, a *app.App) error) error {

	r := newRail(command, verboseFlag)

	return withApp(r.Handle, func(a *app.App) error {

		r.Header()

		err := runCancelable(func(ctx context.Context) error {
			return op(ctx, a)
		})

		return r.Verdict(err, okText)
	})
}
