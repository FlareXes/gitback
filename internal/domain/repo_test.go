package domain

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCloneURLRoundTrip(t *testing.T) {

	cases := []struct {
		kind Kind
		url  string
		want Repo
		key  string
		rel  string
	}{
		{KindRepository, "https://github.com/alice/utils.git",
			Repo{KindRepository, "alice", "utils"}, "alice/utils",
			filepath.Join("repositories", "alice", "utils.git")},
		{KindRepository, "https://github.com/alice/my.repo_v2-x.git",
			Repo{KindRepository, "alice", "my.repo_v2-x"}, "alice/my.repo_v2-x",
			filepath.Join("repositories", "alice", "my.repo_v2-x.git")},
		{KindGist, "https://gist.github.com/abc123.git",
			Repo{KindGist, "", "abc123"}, "gist/abc123",
			filepath.Join("gists", "abc123.git")},
	}

	for _, c := range cases {

		got, err := ParseCloneURL(c.kind, c.url)
		if err != nil {
			t.Fatalf("ParseCloneURL(%q): %v", c.url, err)
		}
		if got != c.want {
			t.Errorf("ParseCloneURL(%q) = %+v, want %+v", c.url, got, c.want)
		}
		if got.Key() != c.key {
			t.Errorf("Key() = %q, want %q", got.Key(), c.key)
		}
		if got.CloneURL() != c.url {
			t.Errorf("CloneURL() = %q, want the original %q", got.CloneURL(), c.url)
		}
		if got.RelPath() != c.rel {
			t.Errorf("RelPath() = %q, want %q", got.RelPath(), c.rel)
		}

		back, err := FromRelPath(got.RelPath())
		if err != nil || back != got {
			t.Errorf("FromRelPath(%q) = %+v, %v; want %+v", got.RelPath(), back, err, got)
		}
	}
}

func TestParseCloneURLRejects(t *testing.T) {

	bad := []struct {
		kind Kind
		url  string
		why  string
	}{
		{KindRepository, "http://github.com/a/b.git", "plain http"},
		{KindRepository, "https://evil.example/a/b.git", "other host"},
		{KindRepository, "https://github.com.evil.example/a/b.git", "host suffix trick"},
		{KindRepository, "https://user:pw@github.com/a/b.git", "credentials in URL"},
		{KindRepository, "https://github.com/a/b.git?x=1", "query"},
		{KindRepository, "https://github.com/a/b.git#frag", "fragment"},
		{KindRepository, "https://github.com/a/b", "missing .git"},
		{KindRepository, "https://github.com/a/b/c.git", "extra segment"},
		{KindRepository, "https://github.com/b.git", "no owner"},
		{KindRepository, "https://github.com/a/..git", "name is .."},
		{KindRepository, "https://github.com/a/.git", "empty name"},
		{KindRepository, "https://github.com/../b.git", "owner is .."},
		{KindRepository, "https://github.com/a/b%2Fc.git", "encoded slash"},
		{KindRepository, "git@github.com:a/b.git", "ssh form"},
		{KindRepository, "https://gist.github.com/abc.git", "gist host for a repository"},
		{KindGist, "https://github.com/a/b.git", "repository URL for a gist"},
		{KindGist, "https://gist.github.com/a/abc.git", "gist with owner segment"},
		{KindGist, "https://gist.github.com/ab-c.git", "bad gist id"},
		{KindRepository, "", "empty"},
		{"nonsense", "https://github.com/a/b.git", "unknown kind"},
	}

	for _, c := range bad {
		if got, err := ParseCloneURL(c.kind, c.url); err == nil {
			t.Errorf("ParseCloneURL(%q) [%s] = %+v, want an error", c.url, c.why, got)
		}
	}
}

func TestFromRelPathRejects(t *testing.T) {

	bad := []string{
		"",
		"repositories/a/b",                // no .git
		"repositories/a/b.git/extra",      // extra segment
		"repositories/b.git",              // missing owner
		"repositories/a/..git",            // name ".."
		"gists/a/b.git",                   // gists have no owner dir
		"quarantine/a/b.git",              // not a mirror kind
		"repositories/../b.git",           // owner ".."
		"repositories/a/b.git.20260101",   // quarantine leftover must be canonicalised first
		strings.Repeat("x/", 5) + "y.git", // nonsense depth
	}

	for _, rel := range bad {
		if got, err := FromRelPath(rel); err == nil {
			t.Errorf("FromRelPath(%q) = %+v, want an error", rel, got)
		}
	}
}

// Two repositories with the same name under different owners were one
// "name" in the old code. They must stay distinct.
func TestSameNameDifferentOwnerIsDistinct(t *testing.T) {

	a, _ := ParseCloneURL(KindRepository, "https://github.com/alice/utils.git")
	b, _ := ParseCloneURL(KindRepository, "https://github.com/bob/utils.git")

	if a == b || a.Key() == b.Key() || a.RelPath() == b.RelPath() {
		t.Errorf("alice/utils and bob/utils collapsed: %+v vs %+v", a, b)
	}
}

// A repository and a gist can never share a Key, so one map can hold both:
// the only way to collide is an owner called "gist", which is refused.
func TestKeysAcrossKindsDoNotCollide(t *testing.T) {

	if r, err := ParseCloneURL(KindRepository, "https://github.com/gist/abc.git"); err == nil {
		t.Errorf("owner \"gist\" accepted as %+v; its Key would equal a gist's", r)
	}
}

func TestDedupe_keepsTheFirstOfEachInOrder(t *testing.T) {

	a := Repo{Kind: KindRepository, Owner: "alice", Name: "utils"}
	b := Repo{Kind: KindRepository, Owner: "bob", Name: "utils"}
	g := Repo{Kind: KindGist, Name: "abc123"}

	got := Dedupe([]Repo{a, b, a, g, b, g})

	want := []Repo{a, b, g}
	if len(got) != len(want) {
		t.Fatalf("Dedupe = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Dedupe = %v, want %v", got, want)
		}
	}

	if got := Dedupe(nil); len(got) != 0 {
		t.Errorf("Dedupe(nil) = %v, want empty", got)
	}
}
