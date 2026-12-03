package watch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/alfaXphoori/AgentTrack/internal/linereader"
	"github.com/alfaXphoori/AgentTrack/internal/model"
	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// fakeSource parses lines "<id> <state> <question>", one turn per line, so the
// engine can be tested without a real transcript format. States: done
// (finished, counted by the old watcher), extra (finished, not counted, like an
// interrupted turn), ready (unfinished with output), open (unfinished, empty).
type fakeSource struct {
	t      *testing.T
	path   string
	parses int
	logged []string
	legacy map[string]int
	src    Source
}

func newFakeSource(t *testing.T) *fakeSource {
	t.Helper()
	home := isolateHome(t)
	startedAnHourAgo(t)

	fs := &fakeSource{t: t, path: filepath.Join(home, "session.log"), legacy: map[string]int{}}
	fs.src = Source{
		Tool:      "fake",
		IdleAfter: time.Minute,
		Parse: func(f *os.File, from int64, _ json.RawMessage) (Parsed, error) {
			fs.parses++
			if _, err := f.Seek(from, 0); err != nil {
				return Parsed{}, err
			}
			lr := linereader.New(f, from, 0)
			var turns []Turn
			for {
				line, start, complete, err := lr.Next()
				if err != nil || !complete {
					break
				}
				parts := strings.SplitN(string(line), " ", 3)
				if len(parts) != 3 {
					continue
				}
				turns = append(turns, Turn{
					ID: parts[0], Start: start,
					Done:   parts[1] == "done" || parts[1] == "extra",
					Ready:  parts[1] != "open",
					Legacy: parts[1] == "done",
					Entry:  model.LogEntry{Question: parts[2]},
				})
			}
			return Parsed{Turns: turns, End: lr.Offset()}, lr.Err()
		},
		LegacyCount: func(p string) (int, bool) {
			n, ok := fs.legacy[p]
			return n, ok
		},
		SaveLegacyCount: func(p string, n int) { fs.legacy[p] = n },
		Log:             func(e model.LogEntry) { fs.logged = append(fs.logged, e.Question) },
	}
	return fs
}

func (fs *fakeSource) write(content string) {
	fs.t.Helper()
	if err := os.WriteFile(fs.path, []byte(content), 0644); err != nil {
		fs.t.Fatal(err)
	}
}

func (fs *fakeSource) add(content string) {
	fs.t.Helper()
	f, err := os.OpenFile(fs.path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		fs.t.Fatal(err)
	}
	f.WriteString(content)
	f.Close()
}

func (fs *fakeSource) expect(want string) {
	fs.t.Helper()
	if got := strings.Join(fs.logged, ","); got != want {
		fs.t.Fatalf("logged %q, want %q", got, want)
	}
}

func TestWatchStateOffsetStopsAtUnfinishedTurn(t *testing.T) {
	fs := newFakeSource(t)
	fs.write("a done qa\nb open qb\n")
	fs.src.Process(fs.path)
	fs.expect("qa")

	st, ok := LoadState("fake", fs.path)
	if !ok || st.Offset != int64(len("a done qa\n")) || st.LegacyTurns != 1 {
		t.Fatalf("state = %+v (ok=%v)", st, ok)
	}
	if fs.legacy[fs.path] != 1 {
		t.Fatalf("legacy count mirrored = %d, want 1", fs.legacy[fs.path])
	}

	// Unchanged file, same idleness: no parse at all.
	n := fs.parses
	fs.src.Process(fs.path)
	if fs.parses != n {
		t.Fatal("unchanged file was parsed again")
	}
}

func TestWatchStateEmittedIDsAreBoundedToUnreadTurns(t *testing.T) {
	fs := newFakeSource(t)
	fs.write("a done qa\nb ready qb\n")
	old := time.Now().Add(-time.Hour)
	os.Chtimes(fs.path, old, old)
	// Pre-existing file with state: start from a primed-empty state so the
	// idle path is exercised rather than priming.
	(&State{Version: watchStateVersion, Path: fs.path}).save("fake")
	fs.src.Process(fs.path)
	fs.expect("qa,qb") // qb logged early: file idle

	st, _ := LoadState("fake", fs.path)
	if strings.Join(st.Emitted, ",") != "b" {
		t.Fatalf("emitted = %v, want only the unfinished turn b", st.Emitted)
	}
	// b is still unfinished, so the offset stays on it and both IDs after it
	// are remembered; nothing before the offset is.
	fs.add("c done qc\n")
	fs.src.Process(fs.path)
	fs.expect("qa,qb,qc")
	st, _ = LoadState("fake", fs.path)
	if strings.Join(st.Emitted, ",") != "b,c" || st.Offset != int64(len("a done qa\n")) {
		t.Fatalf("state = %+v, want offset at b and emitted b,c", st)
	}
}

func TestWatchStateMigrationAndPriming(t *testing.T) {
	fs := newFakeSource(t)
	fs.write("a done qa\nx extra qx\nb done qb\nc done qc\n")
	fs.legacy[fs.path] = 2 // old watcher counted a and b
	fs.src.Process(fs.path)
	fs.expect("qc") // x sat between counted turns: marked, not logged

	fs2 := newFakeSource(t)
	fs2.write("a done qa\n")
	old := time.Now().Add(-2 * time.Hour) // before the watcher started
	os.Chtimes(fs2.path, old, old)
	fs2.src.Process(fs2.path)
	fs2.expect("")
	fs2.add("b done qb\n")
	fs2.src.Process(fs2.path)
	fs2.expect("qb")
}

func TestWatchStateRewriteAndTruncation(t *testing.T) {
	fs := newFakeSource(t)
	fs.write("a done qa\nb done qb\n")
	fs.src.Process(fs.path)
	fs.expect("qa,qb")

	fs.write("a done qa\n") // truncated
	fs.src.Process(fs.path)
	fs.write("z done qz\nb done qb\n") // same size, different head
	fs.src.Process(fs.path)
	fs.expect("qa,qb")

	fs.add("c done qc\n")
	fs.src.Process(fs.path)
	fs.expect("qa,qb,qc")
}

func TestWatchStateFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	fs := newFakeSource(t)
	fs.write("a done qa\n")
	fs.src.Process(fs.path)
	p := watchStatePath("fake", fs.path)
	if !strings.HasPrefix(p, filepath.Join(paths.AppDir(), "state", "v2", "fake")+string(os.PathSeparator)) {
		t.Fatalf("state path %s not under the data dir", p)
	}
	info, err := os.Stat(p)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("state file mode = %v (err %v), want 0600", info.Mode().Perm(), err)
	}
	if dir, _ := os.Stat(filepath.Dir(p)); dir.Mode().Perm() != 0700 {
		t.Fatalf("state dir mode = %v, want 0700", dir.Mode().Perm())
	}
}

func TestClipUTF8(t *testing.T) {
	s := strings.Repeat("ก", 40) // 3 bytes each
	got := ClipUTF8(s, 100)
	if !utf8.ValidString(got) || len(got) != 99 {
		t.Fatalf("ClipUTF8 = %d bytes, valid=%v", len(got), utf8.ValidString(got))
	}
	if ClipUTF8("abc", 100) != "abc" {
		t.Fatal("short string changed")
	}
}

func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	return home
}

func startedAnHourAgo(t *testing.T) {
	prev := StartTime
	StartTime = time.Now().Add(-time.Hour)
	t.Cleanup(func() { StartTime = prev })
}
