package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

// runCancelable runs fn with a context that is cancelled by SIGINT (Ctrl+C)
// or SIGTERM (what systemd sends on a stop), and returns fn's error.
//
// The context is passed down through the engines to exec.CommandContext, so
// a cancellation kills any git, tar or zstd process that is running at that
// moment. fn then returns normally with a cancellation error, which lets
// the code above it clean up in order: partial snapshot files are removed,
// state is saved and the run lock is released, instead of the process being
// killed halfway.
//
// That clean-up is usually instant, but git can take a few seconds to
// exit. So only the first signal asks for it; after printing a message,
// runCancelable hands the signals back to the system, so a second Ctrl+C ends
// the process at once, as it would any other program.
func runCancelable(fn func(ctx context.Context) error) error {

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// done tells the goroutine below that fn finished on its own, so the
	// shutdown message is printed only when a signal interrupted something
	// and not after every ordinary exit.
	done := make(chan struct{})

	go func() {
		select {
		case <-ctx.Done():
			// stop() restores the default signal handling. It comes before the
			// message so that, by the time anyone reads "press Ctrl+C again",
			// doing so already works.
			stop()
			fmt.Fprintln(
				os.Stderr,
				"\n[INFO] stopping: ending git and releasing the lock (press Ctrl+C again to quit now)",
			)
		case <-done:
		}
	}()

	err := fn(ctx)

	close(done)

	return err
}
