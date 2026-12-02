// Package linereader reads newline-delimited records with byte offsets, so a
// reader can resume where it stopped.
package linereader

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
)

// MaxLineSize is the default cap on one line of a watched session file. Longer lines
// (huge tool outputs, pasted files) are skipped rather than buffered.
const MaxLineSize = 64 << 20

// Reader reads newline-delimited records and tracks byte offsets, so a
// caller can resume from Offset() later without re-reading or splitting a
// record that was still being written.
//
// Unlike bufio.Scanner it has no fixed buffer limit that ends the read: a line
// over max (MaxLineSize when 0) is skipped (counted in Skipped) and reading continues after it.
type Reader struct {
	r         *bufio.Reader
	max       int
	pos       int64 // absolute offset of the next unread byte
	committed int64 // offset just past the last newline-terminated line
	buf       []byte
	err       error

	Skipped        int   // lines dropped for being over max
	LastSkippedOff int64 // start offset of the most recent skipped line
}

// New reads r, which is assumed to be positioned at byte offset
// start of the underlying file; offsets it reports are absolute.
func New(r io.Reader, start int64, max int) *Reader {
	if max <= 0 {
		max = MaxLineSize
	}
	return &Reader{r: bufio.NewReaderSize(r, 64<<10), max: max, pos: start, committed: start}
}

// Next returns the next line without its line ending, the absolute offset
// where it starts, and whether it ended with a newline. A final line with no
// newline is returned with complete=false and does not advance Offset, since
// its writer may not have finished it. The returned slice is only valid until
// the next call. At the end of input Next returns io.EOF.
func (lr *Reader) Next() (line []byte, start int64, complete bool, err error) {
	for {
		start = lr.pos
		lr.buf = lr.buf[:0]
		over := false
		for {
			chunk, rerr := lr.r.ReadSlice('\n')
			lr.pos += int64(len(chunk))
			if !over {
				if len(lr.buf)+len(chunk) > lr.max {
					over = true
					lr.buf = lr.buf[:0]
				} else {
					lr.buf = append(lr.buf, chunk...)
				}
			}
			if errors.Is(rerr, bufio.ErrBufferFull) {
				continue
			}
			if rerr == nil { // newline-terminated
				lr.committed = lr.pos
				if over {
					lr.Skipped++
					lr.LastSkippedOff = start
					break // read the next line
				}
				return trimEOL(lr.buf), start, true, nil
			}
			if rerr == io.EOF && lr.pos > start && !over {
				return trimEOL(lr.buf), start, false, nil
			}
			// EOF (possibly after an oversized unterminated tail) or a read error.
			return nil, start, false, rerr
		}
	}
}

// Offset is the absolute offset just past the last complete line, the safe
// place to resume from.
func (lr *Reader) Offset() int64 { return lr.committed }

func trimEOL(b []byte) []byte {
	b = bytes.TrimSuffix(b, []byte{'\n'})
	return bytes.TrimSuffix(b, []byte{'\r'})
}

// Lines iterates over every line, including a final line without a newline
// (whole-file readers want it; a half-written JSON record simply fails to
// parse). Over-long lines are skipped and reading continues; when iteration
// ends a warning naming name is printed to stderr. Check Err afterwards.
//
//	lr := linereader.New(f, 0, 0)
//	for line := range lr.Lines(path) { ... }
//	if err := lr.Err(); err != nil { ... }
func (lr *Reader) Lines(name string) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		defer lr.warnSkipped(name)
		for {
			line, _, _, err := lr.Next()
			if err != nil {
				if err != io.EOF {
					lr.err = err
				}
				return
			}
			if !yield(line) {
				return
			}
		}
	}
}

// Err returns the first read error other than EOF seen by Lines.
func (lr *Reader) Err() error { return lr.err }

func (lr *Reader) warnSkipped(name string) {
	if lr.Skipped > 0 {
		fmt.Fprintf(os.Stderr, "atrack: skipped %d line(s) over %d MB in %s (last at byte %d)\n",
			lr.Skipped, lr.max>>20, name, lr.LastSkippedOff)
	}
}
