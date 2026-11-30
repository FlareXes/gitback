package store

import (
	"path/filepath"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
)

func TestMirrorTree_layout(t *testing.T) {

	tree := MirrorTree{Root: "/data/mirrors"}
	repo := domain.Repo{Kind: domain.KindRepository, Owner: "alice", Name: "utils"}
	gist := domain.Repo{Kind: domain.KindGist, Name: "abc123"}

	for name, c := range map[string][2]string{
		"repository dir":         {tree.KindDir(domain.KindRepository), "/data/mirrors/repositories"},
		"gist dir":               {tree.KindDir(domain.KindGist), "/data/mirrors/gists"},
		"live repository":        {tree.Live(repo), "/data/mirrors/repositories/alice/utils.git"},
		"live gist":              {tree.Live(gist), "/data/mirrors/gists/abc123.git"},
		"quarantine root":        {tree.QuarantineDir(), "/data/mirrors/quarantine"},
		"quarantined repository": {tree.Quarantined(repo), "/data/mirrors/quarantine/repositories/alice/utils.git"},
		"quarantined gist":       {tree.Quarantined(gist), "/data/mirrors/quarantine/gists/abc123.git"},
	} {
		if got, want := c[0], filepath.FromSlash(c[1]); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}
