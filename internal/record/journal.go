package record

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"

	"github.com/leeovery/terrace/internal/seam"
)

// journal is a run's events file, open and locked. Its lock is the run's:
// every append is made under it, and every answer is checked under it, so
// lines never interleave and the first answer to land wins.
type journal struct {
	f *os.File
}

func openJournal(path string) (*journal, error) {
	f, err := lock(path, os.O_APPEND)
	if err != nil {
		return nil, err
	}
	return &journal{f: f}, nil
}

func (j *journal) close() error { return j.f.Close() }

// entries are the journal's entries.
func (j *journal) entries() ([]seam.Entry, error) {
	b, err := readFrom(j.f, 0)
	if err != nil {
		return nil, err
	}
	entries, _, err := readLines(b)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", j.f.Name(), err)
	}
	return entries, nil
}

// append writes e as one line, in one write.
func (j *journal) append(e seam.Entry) error {
	b, err := seam.MarshalEntry(e)
	if err != nil {
		return err
	}
	if err := j.cutTornLine(); err != nil {
		return err
	}
	if _, err := j.f.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("append to %s: %w", j.f.Name(), err)
	}
	return nil
}

// cutTornLine cuts off a last line with no newline. Under the lock only a
// writer that died mid-write leaves one, and no reader takes a line before
// its newline, so none has read it.
func (j *journal) cutTornLine() error {
	info, err := j.f.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	last := make([]byte, 1)
	if _, err := j.f.ReadAt(last, info.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	b, err := readFrom(j.f, 0)
	if err != nil {
		return err
	}
	return j.f.Truncate(int64(bytes.LastIndexByte(b, '\n') + 1))
}

// readFrom is what f holds from offset to its end, read without moving its
// offset.
func readFrom(f *os.File, offset int64) ([]byte, error) {
	return io.ReadAll(io.NewSectionReader(f, offset, math.MaxInt64-offset))
}

// readEntries are the entries of the events file at path, none where there's
// no file.
func readEntries(path string) ([]seam.Entry, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, _, err := readLines(b)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return entries, nil
}

// readLines decodes b's lines, and is what's left after its last newline: a
// line still being written, which waits.
func readLines(b []byte) ([]seam.Entry, []byte, error) {
	var entries []seam.Entry
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return entries, b, nil
		}
		e, err := seam.UnmarshalEntry(b[:i])
		if err != nil {
			return entries, b, fmt.Errorf("event %d: %w", len(entries)+1, err)
		}
		entries = append(entries, e)
		b = b[i+1:]
	}
}
