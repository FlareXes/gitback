package mirror

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/flarexes/gitback/internal/logging"
	"github.com/flarexes/gitback/internal/tools"
)

func TestFormatRuleArgs(t *testing.T) {

	// A git that knows two of the format rules, and two rules about damage.
	help := "fsck.badRefContent\nfsck.badTimezone\nfsck.gitmodulesMissing\nfsck.gitmodulesUrl\nuser.name\n"

	want := []string{"-c", "fsck.badTimezone=warn", "-c", "fsck.gitmodulesUrl=warn"}
	if got := formatRuleArgs(help); !slices.Equal(got, want) {
		t.Errorf("formatRuleArgs() = %q, want %q", got, want)
	}

	if got := formatRuleArgs(""); got != nil {
		t.Errorf("formatRuleArgs(\"\") = %q, want none", got)
	}
}

// gitIn runs git in dir with stdin as its input and returns what it printed.
func gitIn(t *testing.T, dir, stdin string, args ...string) string {
	t.Helper()

	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}

	return strings.TrimSpace(string(out))
}

// makeMalformedRemote is makeRemote plus two branches git fsck objects to: a
// commit with a time zone that old tools wrote, and a .gitmodules file whose
// URL holds a line break, which git repeats in its message.
func makeMalformedRemote(t *testing.T) string {
	t.Helper()

	remote := makeRemote(t)

	const who = "a <a@example.com> 1300000000 "
	addCommit := func(branch, tree, zone string) {
		commit := "tree " + tree + "\nauthor " + who + zone + "\ncommitter " + who + zone + "\n\nx\n"
		id := gitIn(t, remote, commit, "hash-object", "-t", "commit", "-w", "--stdin", "--literally")
		gitIn(t, remote, "", "update-ref", "refs/heads/"+branch, id)
	}

	addCommit("bad-timezone", gitIn(t, remote, "", "rev-parse", "HEAD^{tree}"), "+051800")

	blob := gitIn(t, remote, "[submodule \"x\"]\n\tpath = x\n\turl = \"-bad\\nmissing blob\"\n", "hash-object", "-w", "--stdin")
	addCommit("bad-gitmodules", gitIn(t, remote, "100644 blob "+blob+"\t.gitmodules\n", "mktree"), "+0000")

	return remote
}

// Malformed history used to fail every sync and leave one more full copy in
// quarantine each time.
func TestSyncMirror_malformedHistoryIsNotCorruption(t *testing.T) {

	e := newSyncEngine(t, makeMalformedRemote(t))

	for run := 1; run <= 3; run++ {
		if err := e.syncMirror(context.Background(), testRepo); err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
	}

	if cloned, recovered := e.stats.cloned.Load(), e.stats.recovered.Load(); cloned != 1 || recovered != 0 {
		t.Errorf("cloned %d and recovered %d times, want 1 and 0", cloned, recovered)
	}
	if _, err := os.Stat(e.cfg.Mirrors().Quarantined(testRepo)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a copy was quarantined (stat: %v)", err)
	}
}

// Malformed history must not hide damage in the same mirror.
func TestFsckMirror_damageBesideMalformedHistoryIsCorrupt(t *testing.T) {

	// object is the file that holds one object, made writable. (A clone of a
	// local path copies loose objects as they are.)
	object := func(t *testing.T, mirror, name string) string {
		t.Helper()
		id := gitIn(t, mirror, "", "rev-parse", name)
		file := filepath.Join(mirror, "objects", id[:2], id[2:])
		if err := os.Chmod(file, 0o600); err != nil {
			t.Fatal(err)
		}
		return file
	}

	write := func(t *testing.T, path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name   string
		damage func(t *testing.T, mirror string)
	}{
		{"missing blob", func(t *testing.T, m string) { remove(t, object(t, m, "HEAD:f.txt")) }},
		{"missing tree", func(t *testing.T, m string) { remove(t, object(t, m, "HEAD^{tree}")) }},
		{"missing .gitmodules", func(t *testing.T, m string) { remove(t, object(t, m, "bad-gitmodules:.gitmodules")) }},
		{"corrupt object", func(t *testing.T, m string) { write(t, object(t, m, "HEAD:f.txt"), "junk") }},
		{"corrupt pack", func(t *testing.T, m string) {
			gitIn(t, m, "", "repack", "-adq")
			packs, _ := filepath.Glob(filepath.Join(m, "objects", "pack", "*.pack"))
			if len(packs) != 1 {
				t.Fatalf("packs = %v, want one", packs)
			}
			data, err := os.ReadFile(packs[0])
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-25] ^= 0xff // in the last object, before the checksum
			remove(t, packs[0])        // read-only
			write(t, packs[0], string(data))
		}},
		{"ref to a missing commit", func(t *testing.T, m string) {
			write(t, filepath.Join(m, "refs", "heads", "lost"), strings.Repeat("1", 40)+"\n")
		}},
		{"unreadable ref", func(t *testing.T, m string) {
			write(t, filepath.Join(m, "refs", "heads", "junk"), "junk\n")
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEngine(t, makeMalformedRemote(t))
			if err := e.cloneMirror(context.Background(), testRepo); err != nil {
				t.Fatal(err)
			}

			tt.damage(t, e.mirrorPath(testRepo))

			if err := e.fsckMirror(context.Background(), testRepo); !errors.Is(err, ErrMirrorCorrupt) {
				t.Errorf("err = %v, want ErrMirrorCorrupt", err)
			}
		})
	}
}

// A git that cannot list its settings must still check mirrors.
func TestFsckMirror_worksWithoutTheRuleList(t *testing.T) {

	e := newSyncEngine(t, makeRemote(t))
	if err := e.cloneMirror(context.Background(), testRepo); err != nil {
		t.Fatal(err)
	}

	putFakeGit(t, "[ \"$1\" = help ] && exit 1\nexec "+tools.Path("git")+" \"$@\"")

	if err := e.fsckMirror(context.Background(), testRepo); err != nil {
		t.Errorf("healthy mirror failed its check: %v", err)
	}
	if len(e.fsckRules) != 0 {
		t.Errorf("fsckRules = %q, want none", e.fsckRules)
	}
}

// A mirror that passes only because format rules are warnings must leave a
// trace in the log; one with nothing to report must not.
func TestFsckMirror_logsWarningsOfAPassingCheck(t *testing.T) {

	tests := []struct {
		name   string
		remote func(*testing.T) string
		want   bool
	}{
		{"malformed history", makeMalformedRemote, true},
		{"clean history", makeRemote, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newSyncEngine(t, tt.remote(t))

			logDir := t.TempDir()
			logger, err := logging.New(logDir, t.TempDir(), 1, 30)
			if err != nil {
				t.Fatal(err)
			}
			e.logger = logger

			if err := e.cloneMirror(context.Background(), testRepo); err != nil {
				t.Fatal(err)
			}
			if err := e.fsckMirror(context.Background(), testRepo); err != nil {
				t.Fatal(err)
			}
			logger.Close()

			var log strings.Builder
			files, _ := filepath.Glob(filepath.Join(logDir, "*"))
			for _, file := range files {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				log.Write(data)
			}

			if got := strings.Contains(log.String(), `"event":"mirror.fsck_warnings"`); got != tt.want {
				t.Errorf("fsck_warnings logged = %v, want %v\n%s", got, tt.want, log.String())
			}
		})
	}
}
