package cli

import (
	"context"

	"github.com/flarexes/gitback/internal/app"
)

// homeFlag is the value of the global --home flag; see store.Resolve.
var homeFlag string

// withApp opens the installation, runs fn with it, and closes it again.
// Every command that needs a configured installation starts here.
func withApp(fn func(a *app.App) error) error {
	a, err := app.Open(homeFlag, printLine)
	if err != nil {
		return err
	}
	defer a.Close()

	return fn(a)
}

// workflow runs op against an opened installation with a context that is
// cancelled by Ctrl+C or SIGTERM (see runCancelable).
func workflow(op func(ctx context.Context, a *app.App) error) error {
	return withApp(func(a *app.App) error {
		return runCancelable(func(ctx context.Context) error {
			return op(ctx, a)
		})
	})
}
