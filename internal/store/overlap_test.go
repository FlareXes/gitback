package store

import "testing"

// Equal paths count as inside: that is what lets overlaps refuse a directory
// that is the same as a default one.
func TestInsideOrEqual(t *testing.T) {
	for _, tt := range []struct {
		path, dir string
		want      bool
	}{
		{"/data/a", "/data/a", true},
		{"/data/a/b", "/data/a", true},
		{"/data/a", "/data/a/b", false},
		{"/data/ab", "/data/a", false}, // a string prefix is not a parent
		{"/other", "/data/a", false},
	} {
		if got := insideOrEqual(tt.path, tt.dir); got != tt.want {
			t.Errorf("insideOrEqual(%q, %q) = %v, want %v", tt.path, tt.dir, got, tt.want)
		}
	}
}
