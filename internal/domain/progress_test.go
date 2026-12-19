package domain

import "testing"

func TestProgress_nilDiscardsAndNonNilReceives(t *testing.T) {

	var none Progress
	none.Emit(Event{Kind: EventNote, Text: "ignored"}) // must not panic
	none.StageStarted(StageSync)
	none.Warnf("ignored %d", 1)

	var got []Event
	p := Progress(func(e Event) { got = append(got, e) })

	p.StageStarted(StageDiscover)
	p.Working("fetching repositories, page 1")
	p.Note("a note")
	p.Warnf("careful %d", 2)
	p.StageFinished(StageDiscover, "3 repositories")

	want := []Event{
		{Kind: EventStageStarted, Stage: StageDiscover},
		{Kind: EventWorking, Text: "fetching repositories, page 1"},
		{Kind: EventNote, Text: "a note"},
		{Kind: EventWarning, Text: "careful 2"},
		{Kind: EventStageFinished, Stage: StageDiscover, Text: "3 repositories"},
	}

	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestCount(t *testing.T) {
	for _, tt := range []struct {
		n    int
		want string
	}{{0, "0 repositories"}, {1, "1 repository"}, {2, "2 repositories"}} {
		if got := Count(tt.n, "repository", "repositories"); got != tt.want {
			t.Errorf("Count(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestForm(t *testing.T) {
	for _, tt := range []struct {
		n    int
		want string
	}{{0, "are"}, {1, "is"}, {2, "are"}} {
		if got := Form(tt.n, "is", "are"); got != tt.want {
			t.Errorf("Form(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}
