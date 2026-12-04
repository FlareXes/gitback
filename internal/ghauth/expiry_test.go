package ghauth

import (
	"strings"
	"testing"
	"time"
)

func TestDescribeExpiry(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		expiresAt time.Time
		want      string
		notWant   string
	}{
		{"a week away", now.Add(7*24*time.Hour + time.Hour), "(in 7 day(s))", ""},
		{"later today", now.Add(5 * time.Hour), "(within a day)", "0 day"},
		{"expired days ago", now.Add(-3 * 24 * time.Hour), "expired on", "-"},
		{"expired a moment ago", now.Add(-time.Second), "expired on", "day(s)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DescribeExpiry(tt.expiresAt, now)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("%q does not contain %q", got, tt.want)
			}
			if tt.notWant != "" && strings.Contains(got, tt.notWant) {
				t.Fatalf("%q must not contain %q", got, tt.notWant)
			}
		})
	}
}
