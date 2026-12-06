package cli

import "testing"

// cobra panics when two flags claim the same one-letter shorthand, and only
// when a command runs, so a clash passes every other test and then crashes
// every command. Running the root command's help catches it.
func TestRootCommandFlagsDoNotClash(t *testing.T) {

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("the command line does not start: %v", r)
		}
	}()

	rootCmd.SetArgs([]string{"--help"})
	_ = rootCmd.Execute()
}
