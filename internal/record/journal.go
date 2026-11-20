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
	"slices"
	"syscall"

	"github.com/leeovery/terrace/internal/seam"
)

// journal is a run's events file, open and locked. Its lock is the run's:
// every event is written under it, and every answer checked under it, so
// lines never interleave and the first answer to land wins.
type journal struct {
	f *os.File
	// info is the file's, as it was locked: which file it is.
	info fs.FileInfo
}

// openJournal opens and locks the events file at path, with flag's further
// modes: os.O_CREATE for a new run's.
func openJournal(ctx context.Context, path string, flag int) (*journal, error) {
	f, err := lock(ctx, path, os.O_APPEND|flag)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close() // the stat failed; nothing was written
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	return &journal{f: f, info: info}, nil
}

func (j *journal) close() error { return j.f.Close() }

// pruned reports whether the run's record was deleted while this waited for
// its lock.
func (j *journal) pruned() bool {
	st, ok := j.info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 0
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

// write appends line, whole, in one write, to a file size bytes long. A
// write that fails is cut back off, so no later writer ends a line the
// caller was told failed.
func (j *journal) write(line []byte, size int64) error {
	_, err := j.f.Write(line)
	if err == nil {
		return nil
	}
	if cut := j.f.Truncate(size); cut != nil {
		err = errors.Join(err, fmt.Errorf("cut the failed line back off: %w", cut))
	}
	return fmt.Errorf("append to %s: %w", j.f.Name(), err)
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

// readEntries are the entries of the events file at path, but for those
// of the types skip names, passed over undecoded.
func readEntries(path string, skip ...seam.Type) ([]seam.Entry, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	entries, _, err := readLines(b, skip...)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return entries, nil
}

// readLines decodes b's whole lines, and is how many bytes they take: a last
// line with no newline is still being written, and waits. A line that isn't
// whole JSON, which a writer that died mid-line leaves, and one of an event
// type this terrace doesn't know, are passed over; a line of a type it
// knows, holding a value it doesn't, is refused. A line of a type skip
// names is passed over by the type that leads it, undecoded.
func readLines(b []byte, skip ...seam.Type) ([]seam.Entry, int, error) {
	var (
		entries []seam.Entry
		read    int
	)
	for line := 1; ; line++ {
		i := bytes.IndexByte(b[read:], '\n')
		if i < 0 {
			return entries, read, nil
		}
		if skipped(b[read:read+i], skip) {
			read += i + 1
			continue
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

// skipped reports whether line leads with a type skip names.
func skipped(line []byte, skip []seam.Type) bool {
	if len(skip) == 0 {
		return false
	}
	t, ok := leadingType(line)
	return ok && slices.Contains(skip, t)
}

// readLine decodes one whole line, and reports false for one passed over:
// a line that isn't whole JSON, one of a type this terrace doesn't know,
// and one of a type the state doesn't fold from that holds a value it
// doesn't know, as a later terrace's Progress might. A line the state folds
// from that holds one is refused.
func readLine(b []byte) (seam.Entry, bool, error) {
	if !jsontext.Value(b).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return seam.Entry{}, false, nil
	}
	e, err := seam.UnmarshalEntry(b)
	switch {
	case err == nil:
		return e, true, nil
	case errors.Is(err, seam.ErrUnknownType):
		return seam.Entry{}, false, nil
	}
	if t, ok := leadingType(b); ok && known(t) && !folds(t) {
		return seam.Entry{}, false, nil
	}
	return seam.Entry{}, false, fmt.Errorf("%w: %w", errUnreadLine, err)
}

// known reports whether t is an event type this terrace knows.
func known(t seam.Type) bool {
	_, err := seam.ParseType(string(t))
	return err == nil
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
	if t, ok := leadingType(b); ok && known(t) && !folds(t) {
		return stateLineNone, seam.Entry{}, nil
	}
	if !jsontext.Value(b).IsValid(jsontext.AllowInvalidUTF8(true)) {
		return stateLineNone, seam.Entry{}, nil
	}
	e, err := seam.UnmarshalEntry(b)
	switch {
	case errors.Is(err, seam.ErrUnknownType):
		return stateLineUnknown, seam.Entry{}, nil
	case err != nil:
		return stateLineNone, seam.Entry{}, fmt.Errorf("%w: %w", errUnreadLine, err)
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

// failed is err, which stopped the run's record being opened or read: a
// *NotFoundError where the record is gone, ctx's error where the wait for
// its lock ended, an *UnreadableError where its files are closed to this
// user or hold a line this terrace can't read, and the state folder failing
// otherwise.
func (r *Run) failed(err error) error {
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return &NotFoundError{Code: r.code}
	case errors.Is(err, fs.ErrPermission), errors.Is(err, errUnreadLine):
		return r.unreadable(err)
	}
	return stateFailed(err)
}

// unreadable is err as why the run's record can't be read.
func (r *Run) unreadable(err error) *UnreadableError {
	return &UnreadableError{Code: r.code, Dir: r.path(), Err: err}
}
