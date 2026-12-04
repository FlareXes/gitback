package cli

import (
	"fmt"
	"os"

	"github.com/flarexes/gitback/internal/app"
	"github.com/flarexes/gitback/internal/doctor"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Validate gitback environment",

	RunE: func(cmd *cobra.Command, args []string) error {

		result, err := app.Doctor(homeFlag)
		if err != nil {
			return err
		}

		for _, w := range result.Warnings {
			fmt.Fprintf(os.Stderr, "[WARN] %s\n", w)
		}

		// Only a relocated instance names its home; default output is unchanged.
		if result.Home != "" {
			fmt.Printf("Home: %s\n\n", result.Home)
		}

		printDoctorReport(result.Report)

		// Doctor exists to say whether GitBack can work here. A failed check
		// means it cannot, which is an error (status 1), not a degraded run.
		if n := result.Problems(); n > 0 {
			return fmt.Errorf("doctor found %d problem(s)", n)
		}

		return nil
	},
}

func printDoctorReport(report *doctor.Report) {

	for _, check := range report.Checks {

		if check.Success {
			fmt.Printf("[OK]   %s\n", check.Name)
			continue
		}

		fmt.Printf("[FAIL] %s\n", check.Name)

		if check.Message != "" {
			fmt.Printf("       Reason: %s\n", check.Message)
		}

		if check.Recommendation != "" {
			fmt.Printf("       Recommendation: %s\n", check.Recommendation)
		}
	}
}
