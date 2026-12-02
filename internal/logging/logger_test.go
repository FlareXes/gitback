package logging

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// emitAndRead logs one event through a real Logger and returns the raw line.
func emitAndRead(t *testing.T, home string) string {
	t.Helper()
	dir := t.TempDir()

	l, err := New(dir, home, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	l.Emit(Events.Lock.Acquired)
	l.Close()

	b, err := os.ReadFile(CurrentLogFilePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestLogger_stampsHomeOnEveryEntry(t *testing.T) {
	line := emitAndRead(t, "/srv/backup")

	var e map[string]any
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatal(err)
	}
	if e["home"] != "/srv/backup" {
		t.Fatalf("home = %v, want /srv/backup; line: %s", e["home"], line)
	}
}

func TestLogger_defaultLayoutHasNoHomeKey(t *testing.T) {
	if line := emitAndRead(t, ""); strings.Contains(line, `"home"`) {
		t.Fatalf("default-paths entry carries a home key: %s", line)
	}
}

// A log that cannot be written must be counted, not silently dropped, so the
// person can be told their record of the run is incomplete.
func TestLogger_countsLinesItCouldNotWrite(t *testing.T) {
	l, err := New(t.TempDir(), "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	l.Emit(Events.Lock.Acquired)
	if n, first := l.WriteFailures(); n != 0 || first != nil {
		t.Fatalf("a healthy log reports no failures, got %d, %v", n, first)
	}

	// Closing the file under the logger makes every later write fail, as a
	// removed directory or a full disk would.
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}

	l.Emit(Events.Lock.Acquired)
	l.Emit(Events.Lock.Released)

	n, first := l.WriteFailures()
	if n != 2 || first == nil {
		t.Fatalf("WriteFailures = %d, %v; want 2 and an error", n, first)
	}
}

func TestLogger_nilReportsNoFailures(t *testing.T) {
	var l *Logger
	if n, err := l.WriteFailures(); n != 0 || err != nil {
		t.Fatalf("nil logger: %d, %v", n, err)
	}
}
