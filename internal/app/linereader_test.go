package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

type readLine struct {
	text     string
	start    int64
	complete bool
}

func readAllLines(t *testing.T, lr *lineReader) []readLine {
	t.Helper()
	var got []readLine
	for {
		line, start, complete, err := lr.Next()
		if err == io.EOF {
			return got
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, readLine{string(line), start, complete})
	}
}

func TestLineReaderOffsetsAndPartialTail(t *testing.T) {
	in := "a\r\n\nbc\n{\"half\":"
	lr := newLineReader(strings.NewReader(in), 0, 0)
	got := readAllLines(t, lr)
	want := []readLine{
		{"a", 0, true},
		{"", 3, true},
		{"bc", 4, true},
		{`{"half":`, 7, false},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	// The unterminated tail must not be committed: a resume re-reads it.
	if lr.Offset() != 7 {
		t.Fatalf("Offset = %d, want 7", lr.Offset())
	}
}

func TestLineReaderResumesFromOffset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte("one\ntw"), 0644); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Open(path)
	lr := newLineReader(f, 0, 0)
	readAllLines(t, lr)
	f.Close()
	off := lr.Offset()

	// The writer finishes the record and appends another.
	af, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	af.WriteString("o\nthree\n")
	af.Close()

	f, _ = os.Open(path)
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	lr = newLineReader(f, off, 0)
	got := readAllLines(t, lr)
	if len(got) != 2 || got[0] != (readLine{"two", 4, true}) || got[1] != (readLine{"three", 8, true}) {
		t.Fatalf("resumed lines = %+v", got)
	}
	if lr.Offset() != 14 {
		t.Fatalf("Offset = %d, want 14", lr.Offset())
	}
}

// Lines longer than bufio's internal buffer but under the cap are returned
// whole (the ErrBufferFull path).
func TestLineReaderLongLineUnderCap(t *testing.T) {
	long := strings.Repeat("x", 300<<10)
	lr := newLineReader(iotest.OneByteReader(strings.NewReader(long+"\nend\n")), 0, 1<<20)
	got := readAllLines(t, lr)
	if len(got) != 2 || got[0].text != long || got[1] != (readLine{"end", int64(len(long) + 1), true}) {
		t.Fatalf("got %d lines; second = %+v", len(got), got[len(got)-1])
	}
}

func TestLineReaderSkipsOversizedLines(t *testing.T) {
	big := strings.Repeat("y", 1000)
	in := "first\n" + big + "\nafter\n" + big // oversized unterminated tail
	lr := newLineReader(strings.NewReader(in), 0, 100)
	got := readAllLines(t, lr)
	if len(got) != 2 || got[0].text != "first" || got[1] != (readLine{"after", int64(6 + len(big) + 1), true}) {
		t.Fatalf("got %+v", got)
	}
	if lr.Skipped != 1 || lr.LastSkippedOff != 6 {
		t.Fatalf("Skipped=%d LastSkippedOff=%d, want 1 and 6", lr.Skipped, lr.LastSkippedOff)
	}
	// The oversized tail is unfinished, so the offset stays before it.
	if want := int64(6 + len(big) + 1 + len("after\n")); lr.Offset() != want {
		t.Fatalf("Offset = %d, want %d", lr.Offset(), want)
	}
}

func TestLineReaderLinesIteratorAndErr(t *testing.T) {
	lr := newLineReader(strings.NewReader("a\nb\nc"), 0, 0)
	var got []string
	for line := range lr.Lines("test") {
		got = append(got, string(line))
		if len(got) == 2 {
			break
		}
	}
	if strings.Join(got, ",") != "a,b" || lr.Err() != nil {
		t.Fatalf("got %v err %v", got, lr.Err())
	}

	boom := errors.New("boom")
	lr = newLineReader(io.MultiReader(strings.NewReader("ok\n"), iotest.ErrReader(boom)), 0, 0)
	got = nil
	for line := range lr.Lines("test") {
		got = append(got, string(line))
	}
	if len(got) != 1 || !errors.Is(lr.Err(), boom) {
		t.Fatalf("got %v err %v, want [ok] and boom", got, lr.Err())
	}
}

// Regression for the old bufio.Scanner 1 MB limit: one huge line (a large
// tool output) used to end the scan, silently dropping every later turn.
func TestParseCodexTurnsSurvivesHugeLine(t *testing.T) {
	huge := `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("z", 2<<20) + `"}}`
	lines := []string{
		codexEvent("user_message", "q1"),
		huge,
		codexEvent("agent_message", "a1"),
		codexEvent("task_complete", ""),
		codexEvent("user_message", "q2"),
		codexEvent("agent_message", "a2"),
		codexEvent("task_complete", ""),
	}
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	turns, err := parseCodexTurns(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns, want 2", len(turns))
	}
}
