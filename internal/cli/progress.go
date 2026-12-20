package cli

import (
	"fmt"

	"github.com/flarexes/gitback/internal/domain"
)

// printWarning is the domain.Progress for commands that do not draw a rail
// (init, and health --json): it prints warnings and ignores every other
// event. The library packages never print themselves, so this is how their
// warnings reach the terminal when there is no rail to draw them on.
func printWarning(e domain.Event) {
	if e.Kind == domain.EventWarning {
		fmt.Printf("[WARN] %s\n", e.Text)
	}
}
