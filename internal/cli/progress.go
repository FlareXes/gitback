package cli

import (
	"fmt"

	"github.com/flarexes/gitback/internal/domain"
)

// printWarning is the Progress for commands that do not draw a rail (init):
// it shows warnings and ignores everything else. The library packages never
// print; this is where their warnings reach the terminal when there is no
// rail to hang them on.
func printWarning(e domain.Event) {
	if e.Kind == domain.EventWarning {
		fmt.Printf("[WARN] %s\n", e.Text)
	}
}
