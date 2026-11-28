// internal/logging/logger_test.go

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
		t.Fatalf("default-layout entry carries a home key: %s", line)
	}
}
