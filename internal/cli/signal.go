package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
)

// runCancelable runs fn with a context that is canceled on SIGINT
// (Ctrl+C) or SIGTERM.
//
// Every execute* function in this package already threads its ctx
// parameter down into exec.CommandContext for git/tar/zstd subprocesses,
// so once fn receives a context that is actually wired to the OS
// signal, an in-flight subprocess is killed automatically the moment a
// signal arrives — no further plumbing is needed downstream. Before
// this, every call site passed context.Background(), which can never be
// canceled, so that existing ctx plumbing had nothing to respond to.
//
// fn still returns normally afterward (with a context.Canceled-derived
// error surfaced from whichever subprocess was interrupted), so callers
// such as withLock's deferred unlock still run cleanly — the lock is
// released deliberately rather than only by the kernel reclaiming the
// fd when the process exits.
//
// That clean-up is usually instant, but git can take a few seconds to die.
// So the first signal only asks for it; a second one quits at once. This
// works by handing the signals back to the system after the first: from
// then on Ctrl+C ends the process the way it ends any program.
func runCancelable(fn func(ctx context.Context) error) error {

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	// done lets the goroutine below distinguish "a signal arrived" from
	// "fn finished on its own" so the shutdown message is only printed
	// when a signal actually interrupted something — not on every
	// ordinary, successful exit.
	done := make(chan struct{})

	go func() {
		select {
		case <-ctx.Done():
			// Before the message, so anyone who sees it can already
			// force-quit.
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
