package health

import (
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/config"
	"github.com/flarexes/gitback/internal/store"
)

// A count of one must read as one: "1 mirror was", not "1 mirror(s) were" or
// "1 mirrors".
func TestMessages_agreeWithTheCount(t *testing.T) {
	paths := store.NewWithRoot(t.TempDir())
	cfg := config.Default(paths)

	oneOf := func(r *HealthReport) {
		r.Repositories.Failed = 1
		r.Repositories.Interrupted = 1
		r.Quarantine.Repositories = 1
		r.Orphaned.Mirrors.Repositories = []string{"a/b"}
		r.Orphaned.Quarantine.Repositories = []string{"c/d"}
	}
	manyOf := func(r *HealthReport) {
		r.Repositories.Failed = 2
		r.Gists.Failed = 1
		r.Repositories.Interrupted = 2
		r.Gists.Interrupted = 1
		r.Quarantine.Repositories = 2
		r.Quarantine.Gists = 1
		r.Orphaned.Mirrors.Repositories = []string{"a/b", "a/c"}
		r.Orphaned.Mirrors.Gists = []string{"g"}
		r.Orphaned.Quarantine.Repositories = []string{"c/d", "c/e"}
		r.Orphaned.Quarantine.Gists = []string{"h"}
	}

	tests := []struct {
		name string
		fill func(*HealthReport)
		want []string
		not  []string
	}{
		{
			name: "one",
			fill: oneOf,
			want: []string{
				"1 mirror unhealthy",
				"1 mirror quarantined",
				"1 mirror was not finished when the last run was interrupted; run `gitback sync` to finish it",
				"1 mirror is no longer in the inventory",
				"1 quarantined mirror is no longer in the inventory",
				"keep it as a backup, or remove it from",
				"inspect it in",
			},
			not: []string{"1 mirrors", "(s)", "1 mirror were", "1 mirror are"},
		},
		{
			name: "many",
			fill: manyOf,
			want: []string{
				"3 mirrors unhealthy",
				"3 mirrors quarantined",
				"3 mirrors were not finished when the last run was interrupted; run `gitback sync` to finish them",
				"3 mirrors are no longer in the inventory",
				"3 quarantined mirrors are no longer in the inventory",
				"keep them as a backup, or remove them from",
				"inspect them in",
			},
			not: []string{"(s)"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := &HealthReport{}
			tt.fill(report)

			populateWarnings(&cfg, report)
			populateRecommendations(&cfg, paths, report)

			text := strings.Join(append(report.Warnings, report.Recommendations...), "\n")
			for _, w := range tt.want {
				if !strings.Contains(text, w) {
					t.Errorf("missing %q in:\n%s", w, text)
				}
			}
			for _, n := range tt.not {
				if strings.Contains(text, n) {
					t.Errorf("found %q in:\n%s", n, text)
				}
			}
		})
	}
}
