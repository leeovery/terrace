package record

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"syscall"

	"github.com/leeovery/terrace/internal/seam"
)

// journal is a run's events file, open and locked. Its lock is the run's:
// every event is written under it, and every answer checked under it, so
// lines never interleave and the first answer to land wins.
type journal struct {
	f *os.File
}

// openJournal opens and locks the events file at path, with flag's further
// modes: os.O_CREATE for a new run's.
func openJournal(ctx context.Context, path string, flag int) (*journal, error) {
	f, err := lock(ctx, path, os.O_APPEND|flag)
	if err != nil {
		return nil, err
	}
	return &journal{f: f}, nil
}

func (j *journal) close() error { return j.f.Close() }

// pruned reports whether the run's record was deleted while this waited for
// its lock.
func (j *journal) pruned() (bool, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(j.f.Fd()), &st); err != nil {
		return false, fmt.Errorf("fstat %s: %w", j.f.Name(), err)
	}
	return st.Nlink == 0, nil
}

// closeTail ends a last line that has no newline with one, and is the
// file's length after. Under the lock only a writer that died mid-line
// leaves one: the line is kept as it is, and readers pass over it, as it
// isn't whole JSON.
func (j *journal) closeTail() (int64, error) {
	info, err := j.f.Stat()
	if err != nil || info.Size() == 0 {
		return 0, err
	}
	last := make([]byte, 1)
	if _, err := j.f.ReadAt(last, info.Size()-1); err != nil {
		return 0, err
	}
	if last[0] == '\n' {
		return info.Size(), nil
	}
	if _, err := j.f.Write([]byte{'\n'}); err != nil {
		return 0, fmt.Errorf("close the torn line of %s: %w", j.f.Name(), err)
	}
	return info.Size() + 1, nil
}

// write appends line, whole, in one write.
func (j *journal) write(line []byte) error {
	if _, err := j.f.Write(line); err != nil {
		return fmt.Errorf("append to %s: %w", j.f.Name(), err)
	}
	return nil
}

// sync puts what's written on disk.
func (j *journal) sync() error {
	if err := j.f.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", j.f.Name(), err)
	}
	return nil
}

// readFrom is what f holds from offset to its end, read without moving its
// offset.
func readFrom(f *os.File, offset int64) ([]byte, error) {
	return io.ReadAll(io.NewSectionReader(f, offset, math.MaxInt64-offset))
}

// readEntries are the entries of the events file at path.
func readEntries(path string) ([]seam.Entry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	entries, _, err := readLines(b)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return entries, nil
}

// readLines decodes b's whole lines, and is how many bytes they take: a last
// line with no newline is still being written, and waits. A line that isn't
// whole JSON, which a writer that died mid-line leaves, and one of an event
// type this terrace doesn't know, are passed over; a line of a type it
// knows, holding a value it doesn't, is refused.
func readLines(b []byte) ([]seam.Entry, int, error) {
	var (
		entries []seam.Entry
		read    int
	)
	for line := 1; ; line++ {
		i := bytes.IndexByte(b[read:], '\n')
		if i < 0 {
			return entries, read, nil
		}
		e, ok, err := readLine(b[read : read+i])
		if err != nil {
			return entries, read, fmt.Errorf("line %d: %w", line, err)
		}
		if ok {
			entries = append(entries, e)
		}
		read += i + 1
	}
}

// readLine decodes one whole line, and reports false for one passed over.
func readLine(b []byte) (seam.Entry, bool, error) {
	if !jsontext.Value(b).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return seam.Entry{}, false, nil
	}
	e, err := seam.UnmarshalEntry(b)
	if errors.Is(err, seam.ErrUnknownType) {
		return seam.Entry{}, false, nil
	}
	return e, err == nil, err
}

// stateLine is what a line is to a run's state.
type stateLine int

const (
	// stateLineNone is a line the state doesn't fold from: a known event that
	// leaves it as it was, or a line that isn't whole JSON.
	stateLineNone stateLine = iota
	// stateLineFolds is an event the state folds from.
	stateLineFolds
	// stateLineUnknown is an event of a type this terrace doesn't know,
	// which a later one may fold from.
	stateLineUnknown
)

// readStateLine reads what one whole line is to a run's state, and its
// entry where it folds. A line of a known type the state doesn't fold from
// is passed over by its type alone, unread, so the tools' output costs
// little; a line of a type it folds from, holding a value this terrace
// doesn't know, is refused.
func readStateLine(b []byte) (stateLine, seam.Entry, error) {
	if t, ok := leadingType(b); ok && !folds(t) {
		if _, err := seam.ParseType(string(t)); err == nil {
			return stateLineNone, seam.Entry{}, nil
		}
	}
	if !jsontext.Value(b).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return stateLineNone, seam.Entry{}, nil
	}
	e, err := seam.UnmarshalEntry(b)
	switch {
	case errors.Is(err, seam.ErrUnknownType):
		return stateLineUnknown, seam.Entry{}, nil
	case err != nil:
		return stateLineNone, seam.Entry{}, err
	case !folds(e.Event.Type()):
		return stateLineNone, seam.Entry{}, nil
	}
	return stateLineFolds, e, nil
}

// leadingType is the event type a line names as its first member, as the
// record writes it, and false where it starts otherwise.
func leadingType(b []byte) (seam.Type, bool) {
	d := jsontext.NewDecoder(bytes.NewReader(b), jsontext.AllowInvalidUTF8(true))
	if tok, err := d.ReadToken(); err != nil || tok.Kind() != '{' {
		return "", false
	}
	if tok, err := d.ReadToken(); err != nil || tok.String() != "type" {
		return "", false
	}
	tok, err := d.ReadToken()
	if err != nil || tok.Kind() != '"' {
		return "", false
	}
	return seam.Type(tok.String()), true
}

// notFound translates an events file gone missing into the run's absence.
func (r *Run) notFound(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return &NotFoundError{Code: r.code}
	}
	return err
}
