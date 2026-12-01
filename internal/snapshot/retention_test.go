package snapshot

import (
	"reflect"
	"sort"
	"testing"
)

func TestPlanRetention(t *testing.T) {

	tests := []struct {
		name  string
		files []string
		keep  int
		want  []string
	}{
		{
			name:  "keeps newest complete ones",
			files: []string{"2026-01-01T00-00-00Z.tar.zst", "2026-01-02T00-00-00Z.tar.zst", "2026-01-03T00-00-00Z.tar.zst"},
			keep:  2,
			want:  []string{"2026-01-01T00-00-00Z.tar.zst"},
		},
		{
			// The bug this guards: with keep=2, three partial snapshots
			// used to push both good ones out.
			name: "partial snapshots never push complete ones out",
			files: []string{
				"2026-01-01T00-00-00Z.tar.zst",
				"2026-01-02T00-00-00Z.tar.zst",
				"2026-01-03T00-00-00Z.partial.tar.zst",
				"2026-01-04T00-00-00Z.partial.tar.zst",
				"2026-01-05T00-00-00Z.partial.tar.zst",
			},
			keep: 2,
			want: nil,
		},
		{
			name: "a newer complete snapshot supersedes older partial ones",
			files: []string{
				"2026-01-01T00-00-00Z.tar.zst",
				"2026-01-02T00-00-00Z.partial.tar.zst",
				"2026-01-03T00-00-00Z.tar.zst",
				"2026-01-04T00-00-00Z.partial.tar.zst",
			},
			keep: 5,
			want: []string{"2026-01-02T00-00-00Z.partial.tar.zst"},
		},
		{
			name:  "only partial snapshots: keep them all",
			files: []string{"2026-01-01T00-00-00Z.partial.tar.zst", "2026-01-02T00-00-00Z.partial.tar.zst"},
			keep:  1,
			want:  nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := planRetention(tt.files, tt.keep)
			sort.Strings(got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("planRetention = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestArchiveName(t *testing.T) {
	if got := archiveName("2026-01-01T00-00-00Z", false); got != "2026-01-01T00-00-00Z.tar.zst" {
		t.Errorf("complete = %q", got)
	}
	if got := archiveName("2026-01-01T00-00-00Z", true); got != "2026-01-01T00-00-00Z.partial.tar.zst" {
		t.Errorf("partial = %q", got)
	}
	if !isPartial(archiveName("x", true)) || isPartial(archiveName("x", false)) {
		t.Error("isPartial disagrees with archiveName")
	}
}
