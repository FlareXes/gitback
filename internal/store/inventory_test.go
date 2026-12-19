package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/domain"
)

func TestInventory_roundTrip(t *testing.T) {

	path := filepath.Join(t.TempDir(), "repositories.txt")

	want := []domain.Repo{
		{Kind: domain.KindRepository, Owner: "alice", Name: "utils"},
		{Kind: domain.KindRepository, Owner: "bob", Name: "utils"},
	}

	if err := WriteInventory(path, want); err != nil {
		t.Fatalf("write: %v", err)
	}

	// The file stays a plain list of clone URLs a person can read.
	raw, _ := os.ReadFile(path)
	if got, wantText := string(raw), "https://github.com/alice/utils.git\nhttps://github.com/bob/utils.git\n"; got != wantText {
		t.Errorf("file = %q, want %q", got, wantText)
	}

	got, err := ReadInventory(path, domain.KindRepository)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read back %+v, want %+v", got, want)
	}
}

// Blank lines and surrounding whitespace were always tolerated.
func TestReadInventory_skipsBlankLinesAndTrims(t *testing.T) {

	path := filepath.Join(t.TempDir(), "gists.txt")
	text := "\n  https://gist.github.com/abc123.git  \n\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadInventory(path, domain.KindGist)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := []domain.Repo{{Kind: domain.KindGist, Name: "abc123"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A bad line must stop the read and say where, not be skipped (the repo
// would silently stop being backed up) or guessed at.
func TestReadInventory_badLine_errorNamesFileAndLine(t *testing.T) {

	path := filepath.Join(t.TempDir(), "repositories.txt")
	text := "https://github.com/alice/utils.git\nhttps://evil.example/x/y.git\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	_, err := ReadInventory(path, domain.KindRepository)
	if err == nil {
		t.Fatal("want an error for a clone URL on another host")
	}
	for _, part := range []string{path, "line 2"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not mention %q", err, part)
		}
	}
}

// A missing file stays distinguishable: callers treat it as "discover
// has not run yet" rather than as a failure.
func TestReadInventory_missingFile_isNotExist(t *testing.T) {

	_, err := ReadInventory(filepath.Join(t.TempDir(), "nope.txt"), domain.KindRepository)
	if !os.IsNotExist(err) {
		t.Errorf("err = %v, want a not-exist error", err)
	}
}

// A repo listed twice (a hand-edited file, or an older discovery run) is read
// once, so two workers never get the same mirror.
func TestReadInventory_aRepoListedTwiceIsReadOnce(t *testing.T) {

	path := filepath.Join(t.TempDir(), "repositories.txt")
	text := "https://github.com/alice/utils.git\nhttps://github.com/bob/tools.git\nhttps://github.com/alice/utils.git\n"
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadInventory(path, domain.KindRepository)
	if err != nil {
		t.Fatal(err)
	}

	want := []domain.Repo{
		{Kind: domain.KindRepository, Owner: "alice", Name: "utils"},
		{Kind: domain.KindRepository, Owner: "bob", Name: "tools"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, want %+v", got, want)
	}
}
