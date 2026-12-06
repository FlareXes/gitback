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

// withApp opens the installation, runs fn with it, and closes it again.
// progress receives what the installation reports while it is open.
func withApp(progress domain.Progress, fn func(a *app.App) error) error {
	a, err := app.Open(homeFlag, progress)
	if err != nil {
		return err
	}
	defer a.Close()

	return fn(a)
}

// workflow runs op against an opened installation with a context that is
// cancelled by Ctrl+C or SIGTERM (see runCancelable), and prints what it does
// as a rail: header, one block per stage, a closing line with the verdict.
//
// okText is the closing words when op succeeds.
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
