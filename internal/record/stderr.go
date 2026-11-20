package record

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

// stderrWindow is how much of each end of the run's stderr Stderr reads: a
// Go process that dies says why first, then dumps its goroutines, which can
// run long, and its last lines are where the dump ends.
const stderrWindow = 64 << 10

// Stderr is what the run's process wrote to its stderr, as lines: the last
// n, and ahead of them, where it comes earlier, the first line that says
// why a Go process died, a panic or a fatal error. Each line is as written
// but for bytes that aren't UTF-8, each run of which reads as one U+FFFD,
// so a line always prints as JSON; the last needs no newline after it. Of
// a file longer than stderrWindow it reads each end alone, and leaves out
// a line either cuts short. Blank lines at the end go too, so it's nil
// where nothing else is left. Where the state folder fails, its error is a
// *StateError.
func (r *Run) Stderr(n int) ([]string, error) {
	f, err := os.Open(r.path(stderrFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, r.stderrFailed(err)
	}
	defer func() { _ = f.Close() }() // read only
	info, err := f.Stat()
	if err != nil {
		return nil, r.stderrFailed(err)
	}
	size := info.Size()
	head, err := readSpan(f, 0, min(size, stderrWindow), size)
	if err != nil {
		return nil, r.stderrFailed(err)
	}
	from := max(size-stderrWindow, 0)
	tail, err := readSpan(f, from, size-from, size)
	if err != nil {
		return nil, r.stderrFailed(err)
	}
	return stderrLines(head, tail, n), nil
}

func (r *Run) stderrFailed(err error) error {
	return stateFailed(fmt.Errorf("stderr of run %s: %w", r.code, err))
}

// span is the bytes of a file of size bytes from offset at, and whether
// they start mid-line.
type span struct {
	b        []byte
	at, size int64
	midLine  bool
}

// readSpan is the n bytes of f, of size bytes, from off, read with the byte
// before them, which says whether they start mid-line.
func readSpan(f *os.File, off, n, size int64) (span, error) {
	from := max(off-1, 0)
	b := make([]byte, off-from+n)
	if _, err := f.ReadAt(b, from); err != nil && !errors.Is(err, io.EOF) {
		return span{}, err
	}
	before, b := b[:off-from], b[off-from:]
	return span{b: b, at: off, size: size, midLine: len(before) > 0 && before[0] != '\n'}, nil
}

// line is a line of a file, and the offset it starts at.
type line struct {
	text string
	at   int64
}

// lines are the span's whole lines: its first where it starts mid-line, and
// its last where it ends short of the file's end with no newline, are cut
// short, and go.
func (s span) lines() []line {
	var out []line
	at, b := s.at, s.b
	for len(b) > 0 {
		text, rest, ended := bytes.Cut(b, []byte("\n"))
		cutFirst := at == s.at && s.midLine
		cutLast := !ended && s.at+int64(len(s.b)) < s.size
		if !cutFirst && !cutLast {
			out = append(out, line{text: string(text), at: at})
		}
		at += int64(len(text)) + 1
		b = rest
	}
	return out
}

// stderrLines are the lines Stderr gives of a file whose first bytes are
// head and whose last are tail.
func stderrLines(head, tail span, n int) []string {
	last := tail.lines()
	for len(last) > 0 && last[len(last)-1].text == "" {
		last = last[:len(last)-1]
	}
	last = last[max(len(last)-n, 0):]
	var out []string
	if cause, ok := causeIn(head.lines()); ok && (len(last) == 0 || cause.at < last[0].at) {
		out = append(out, cause.text)
	}
	for _, l := range last {
		out = append(out, l.text)
	}
	for i := range out {
		out[i] = strings.ToValidUTF8(out[i], "\uFFFD")
	}
	return out
}

// causeIn is the first of lines that says why a Go process died.
func causeIn(lines []line) (line, bool) {
	for _, l := range lines {
		if strings.HasPrefix(l.text, "panic:") || strings.HasPrefix(l.text, "fatal error:") {
			return l, true
		}
	}
	return line{}, false
}
