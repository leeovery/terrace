package record

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
)

// A run's state file is a checkpoint of the lines its state folds from, so a
// reader folds those, then reads on from where the checkpoint ends, not the
// whole events file, whose lines are mostly the tools' output. Its first
// line is a header; then come the lines, as the events file holds them,
// newlines and all: every event the state folds from, and every event of a
// type this terrace doesn't know, so a terrace that rewrites it loses
// nothing a later one wrote.
//
// It's written once the events file is on disk as far as it reaches, so it
// may lag behind the events file but never lead it, a crash included. A
// reader trusts it only where its version is this terrace's, and its last
// line is in the events file where the header says, byte for byte;
// otherwise it folds the events file whole.
type stateHeader struct {
	// V is the format's version.
	V int `json:"v"`
	// End is how far into the events file the checkpoint reaches, to a
	// line's end: no line past its last before End is one the state folds
	// from.
	End int64 `json:"end"`
	// Last is where its last line starts in the events file.
	Last int64 `json:"last"`
}

const (
	// stateVersion is the state file's format, which this terrace writes and
	// trusts alone.
	stateVersion = 1
	// checkpointEvery is how much of the events file may build up past the
	// checkpoint's end before a writer moves it on, so the tail a reader
	// reads on through stays short.
	checkpointEvery = 1 << 20
)

// view is a run's record as read: the lines its state folds from, and those
// of types this terrace doesn't know, newlines and all; where the last of
// them starts; the state they fold to; how far into the events file it has
// read, always to a line's end; and how far the checkpoint on disk reaches,
// as far as the reader knows.
type view struct {
	kept  [][]byte
	last  int64
	st    RunState
	read  int64
	saved int64
}

// loadState is the checkpoint in the state file at path, where events bears
// it out, and false where it doesn't, or where the state file is missing,
// unreadable or another version's: the state file is a cache, and never
// fails a read.
func loadState(path string, events *os.File) (view, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return view{}, false
	}
	head, rest, _ := bytes.Cut(b, []byte{'\n'})
	var h stateHeader
	if err := json.Unmarshal(head, &h); err != nil || h.V != stateVersion {
		return view{}, false
	}
	lines := splitLines(rest)
	if len(lines) == 0 || !bearsOut(events, h, lines[len(lines)-1]) {
		return view{}, false
	}
	v := view{last: h.Last, read: h.End, saved: h.End}
	for _, line := range lines {
		kind, e, err := readStateLine(line[:len(line)-1])
		if err != nil || kind == stateLineNone {
			return view{}, false
		}
		v.keep(line, kind, e)
	}
	return v, true
}

// bearsOut reports whether events holds last where h says, and a line's end
// at h.End.
func bearsOut(events *os.File, h stateHeader, last []byte) bool {
	n := int64(len(last))
	if h.Last < 0 || h.Last+n > h.End {
		return false
	}
	got := make([]byte, n)
	if _, err := events.ReadAt(got, h.Last); err != nil || !bytes.Equal(got, last) {
		return false
	}
	if h.End == h.Last+n {
		return true
	}
	end := make([]byte, 1)
	_, err := events.ReadAt(end, h.End-1)
	return err == nil && end[0] == '\n'
}

// splitLines are b's lines, each with its newline; a last line with none is
// left out.
func splitLines(b []byte) [][]byte {
	var lines [][]byte
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return lines
		}
		lines = append(lines, b[:i+1])
		b = b[i+1:]
	}
}

// readOn is v with the lines written since it was read folded in. Where a
// line can't be read, it's v as far as the line before, with the error.
func readOn(events *os.File, v view) (view, error) {
	b, err := readFrom(events, v.read)
	if err != nil {
		return v, fmt.Errorf("read %s: %w", events.Name(), err)
	}
	for _, line := range splitLines(b) {
		kind, e, err := readStateLine(line[:len(line)-1])
		if err != nil {
			return v, fmt.Errorf("the line at byte %d of %s: %w", v.read, events.Name(), err)
		}
		if kind != stateLineNone {
			v.keep(slices.Clone(line), kind, e)
			v.last = v.read
		}
		v.read += int64(len(line))
	}
	return v, nil
}

// keep adds line to v, folding its entry in where the state folds from it.
func (v *view) keep(line []byte, kind stateLine, e seam.Entry) {
	v.kept = append(v.kept, line)
	if kind == stateLineFolds {
		v.st.Apply(e)
	}
}

// writeState writes v's checkpoint to the state file at path, whole.
func writeState(path string, v view) error {
	head, err := json.Marshal(stateHeader{V: stateVersion, End: v.read, Last: v.last})
	if err != nil {
		return err
	}
	b := append(head, '\n')
	for _, line := range v.kept {
		b = append(b, line...)
	}
	if err := writeFile(path, b); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
