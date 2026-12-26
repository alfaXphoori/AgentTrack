package cli

import (
	"path/filepath"
	"testing"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/gofrs/flock"
)

func TestWatcherStates(t *testing.T) {
	t.Setenv("ATRACK_HOME", t.TempDir())
	running := func() (names []string) {
		for _, w := range watcherStates() {
			if w.Running {
				names = append(names, w.Name)
			}
		}
		return names
	}
	if got := running(); len(got) != 0 {
		t.Fatalf("without lock files %v run", got)
	}
	l := flock.New(filepath.Join(paths.AppDir(), "aider_watcher.lock"))
	if ok, err := l.TryLock(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := running(); len(got) != 1 || got[0] != "Aider" {
		t.Fatalf("running = %v, want Aider", got)
	}
	l.Unlock()
	if got := running(); len(got) != 0 {
		t.Fatalf("after unlock %v run", got)
	}
	// Looking must not keep a watcher from starting.
	if ok, err := l.TryLock(); !ok || err != nil {
		t.Fatal("lock not free after a check", err)
	}
	l.Unlock()
}
