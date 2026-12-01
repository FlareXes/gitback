package domain

import "testing"

func TestProgress_nilDiscardsAndNonNilReceives(t *testing.T) {

	var none Progress
	none.Line("ignored") // must not panic
	none.Linef("ignored %d", 1)

	var got []string
	p := Progress(func(line string) { got = append(got, line) })
	p.Line("a")
	p.Linef("b %d", 2)
	p.Line("")

	if len(got) != 3 || got[0] != "a" || got[1] != "b 2" || got[2] != "" {
		t.Errorf("got %q", got)
	}
}
