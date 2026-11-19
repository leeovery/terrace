package runner

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// recorder keeps what it's written, from one goroutine, for another to
// read.
type recorder struct {
	mu  sync.Mutex
	got bytes.Buffer
}

func (r *recorder) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.got.Write(p)
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.got.String()
}

// failing refuses every write.
type failing struct{ err error }

func (f failing) Write([]byte) (int, error) { return 0, f.err }

// followed is a file of the test's own holding held, the child's end of it
// open to append, as a run's log is, and the run's end of it open from
// where it ends.
type followed struct {
	child *os.File
	from  *os.File
}

func newFollowed(t *testing.T, held string) followed {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(path, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	child, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Close() })
	from, err := openAtEnd(child)
	if err != nil {
		t.Fatalf("openAtEnd(%s) error = %v", path, err)
	}
	t.Cleanup(func() { _ = from.Close() })
	return followed{child: child, from: from}
}

// write writes s to the file, as the child would.
func (f followed) write(t *testing.T, s string) {
	t.Helper()
	if _, err := io.WriteString(f.child, s); err != nil {
		t.Fatal(err)
	}
}

// following follows f into to until ended closes, waiting for each write
// through wait, and gives follow's error once it returns. A wait that
// sleeps waits on the bubble's clock alone.
func (f followed) following(to io.Writer, ended <-chan struct{}, wait func(time.Duration) error) <-chan error {
	returned := make(chan error, 1)
	go func() { returned <- tail{file: f.child, from: f.from, to: to, wait: wait}.follow(ended) }()
	return returned
}

// Each write reaches the caller once the reader wakes, whole lines or not,
// nothing lost or handed over twice: a line written in pieces arrives in
// pieces, as through a pipe.
func TestFollowHandsOverEachWriteAsTheFileGrows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFollowed(t, "")
		var out recorder
		ended := make(chan struct{})
		returned := f.following(&out, ended, sleep)

		var got []string
		for _, piece := range []string{"fir", "st\nsec", "ond\n"} {
			f.write(t, piece)
			synctest.Sleep(endPoll)
			got = append(got, out.String())
		}
		close(ended)

		if err := <-returned; err != nil {
			t.Errorf("follow() = %v, want nil", err)
		}
		if want := []string{"fir", "first\nsec", "first\nsecond\n"}; strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("follow() handed over %q after each write, want %q", got, want)
		}
	})
}

// What the child wrote before the run's group ended is read to the file's
// end once it has, more than a read's buffer of it, and a last line with
// no newline, within a wait for a write.
func TestFollowReadsTheFileToItsEndOnceTheRunHasEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFollowed(t, "")
		want := strings.Repeat("a line the child wrote\n", 5000) + "its last, with no newline"
		var out recorder
		ended := make(chan struct{})
		returned := f.following(&out, ended, sleep)
		synctest.Wait()
		started := time.Now()

		f.write(t, want)
		close(ended)

		if err := <-returned; err != nil || out.String() != want {
			t.Errorf("follow() = %v, handing over %d bytes, want nil and the %d written", err, len(out.String()), len(want))
		}
		if took := time.Since(started); took > endPoll {
			t.Errorf("follow() took %v to read the file to its end, want no more than a wait, %v", took, endPoll)
		}
	})
}

// A writer that fails stops being written: follow returns its error, not
// waiting for the run's end, while the child writes on to the file.
func TestFollowStopsAtAWriterThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFollowed(t, "")
		full := errors.New("full")
		ended := make(chan struct{})
		defer close(ended)
		returned := f.following(failing{full}, ended, sleep)

		f.write(t, "a line\n")
		synctest.Sleep(endPoll)

		select {
		case err := <-returned:
			if !errors.Is(err, full) || !errors.Is(err, ErrFollowFailed) {
				t.Errorf("follow() = %v, want the writer's error, an ErrFollowFailed", err)
			}
		default:
			t.Error("follow() still running past a writer that failed, want it returned")
		}
	})
}

// A wait that fails, as a kqueue gone bad, loses nothing: the file is read
// every endPoll from then on, as it grows, to its end, and the wait's
// error is the follow's, so the run never reads as a clean end.
func TestFollowReadsOnPastAWaitThatFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFollowed(t, "")
		gone := errors.New("the watch is gone")
		var out recorder
		ended := make(chan struct{})
		returned := f.following(&out, ended, func(time.Duration) error { return gone })

		f.write(t, "first\n")
		synctest.Sleep(2 * endPoll)
		f.write(t, "second\n")
		synctest.Sleep(2 * endPoll)
		got := out.String()
		f.write(t, "last\n")
		close(ended)
		err := <-returned

		if got != "first\nsecond\n" || out.String() != "first\nsecond\nlast\n" {
			t.Errorf("follow() handed over %q as the run went, %q in all, want each line as it was written", got, out.String())
		}
		if !errors.Is(err, gone) || !errors.Is(err, ErrFollowFailed) {
			t.Errorf("follow() = %v, want the wait's error, an ErrFollowFailed", err)
		}
	})
}

// watch watches f's file for writes, until the test ends.
func watch(t *testing.T, f *os.File) writes {
	t.Helper()
	w, err := watchWrites(f)
	if err != nil {
		t.Fatalf("watchWrites(%s) error = %v", f.Name(), err)
	}
	t.Cleanup(func() { _ = w.close() })
	return w
}

// The watch wakes its reader at a write, as a pipe's read would wake,
// whether the write came since its last wait or comes during one: never
// after the whole wait. A kqueue's wait is real I/O, which no bubble's
// clock drives.
func TestWatchWakesAtAWrite(t *testing.T) {
	f := newFollowed(t, "")
	w := watch(t, f.from)
	woke := make(chan error, 1)

	go func() { woke <- w.wait(time.Minute) }()
	f.write(t, "a line\n")

	select {
	case err := <-woke:
		if err != nil {
			t.Errorf("wait() = %v, want nil", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("wait() still waiting 10s after a write, want it woken at the write")
	}
}

// A write wakes one wait, not every wait after it, which would spin; a
// wait no write ends ends once its time has passed.
func TestWatchWakesOnceForAWrite(t *testing.T) {
	f := newFollowed(t, "")
	w := watch(t, f.from)
	f.write(t, "a line\n")
	if err := w.wait(time.Minute); err != nil {
		t.Fatalf("wait() after a write = %v", err)
	}
	const quiet = 20 * time.Millisecond
	started := time.Now()

	err := w.wait(quiet)

	if took := time.Since(started); err != nil || took < quiet {
		t.Errorf("wait(%v) with no write since the last = %v after %v, want nil once its time had passed", quiet, err, took)
	}
}

// A run reads only what's written to its file once it starts: what the
// file held before, as an earlier run's log, isn't the run's.
func TestOpenAtEndReadsOnlyWhatsWrittenAfter(t *testing.T) {
	f := newFollowed(t, "an earlier run's line\n")

	f.write(t, "the run's line\n")
	got, err := io.ReadAll(f.from)

	if err != nil || string(got) != "the run's line\n" {
		t.Errorf("openAtEnd() then read %q, %v, want the run's line alone", got, err)
	}
}

// openLog opens the file at path, making it where it isn't there, with
// flag, closing it once the test ends.
func openLog(t *testing.T, path string, flag int) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, flag|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// A file open to write and to append can be streamed through, whether or
// not it's open to read too.
func TestFollowableTakesAFileOpenToWriteAndAppend(t *testing.T) {
	tests := []struct {
		name string
		flag int
	}{
		{"to write", os.O_WRONLY | os.O_APPEND},
		{"to read and write", os.O_RDWR | os.O_APPEND},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := openLog(t, filepath.Join(t.TempDir(), "log"), tt.flag)

			if err := Followable(f); err != nil {
				t.Errorf("Followable(file open %s and append) = %v, want nil", tt.name, err)
			}
		})
	}
}

// A run streams only through a regular file, open to write and to append,
// that its name still opens: a pipe would die with its reader; a file the
// child can't write would hold nothing; one it writes from its start would
// write over an earlier phase's output, never growing past where the run
// reads from; and a name since given to another file would be read in
// place of the one the child writes. Nothing runs: the binary isn't there,
// so a run that started would fail for that instead.
func TestStreamFileRefusesAFileItCantFollow(t *testing.T) {
	cmd := Command{Name: "terrace-no-such-binary"}
	tests := []struct {
		name string
		// setup is the file the run is given.
		setup func(t *testing.T) *os.File
	}{
		{name: "none", setup: func(*testing.T) *os.File { return nil }},
		{name: "a pipe", setup: func(t *testing.T) *os.File {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = errors.Join(r.Close(), w.Close()) })
			return w
		}},
		{name: "a folder", setup: func(t *testing.T) *os.File {
			dir, err := os.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = dir.Close() })
			return dir
		}},
		{name: "one open to write from its start", setup: func(t *testing.T) *os.File {
			return openLog(t, filepath.Join(t.TempDir(), "log"), os.O_WRONLY)
		}},
		{name: "one open to read and write from its start", setup: func(t *testing.T) *os.File {
			return openLog(t, filepath.Join(t.TempDir(), "log"), os.O_RDWR)
		}},
		{name: "one open to append, but only to read", setup: func(t *testing.T) *os.File {
			return openLog(t, filepath.Join(t.TempDir(), "log"), os.O_RDONLY|os.O_APPEND)
		}},
		{name: "one whose name another file has since taken", setup: func(t *testing.T) *os.File {
			child := newFollowed(t, "").child
			other := filepath.Join(t.TempDir(), "other")
			if err := os.WriteFile(other, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(other, child.Name()); err != nil {
				t.Fatal(err)
			}
			return child
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Exec{}.StreamFile(t.Context(), cmd, FileOutput{File: tt.setup(t), Out: io.Discard})

			if !errors.Is(err, ErrUnfollowable) || !errors.Is(err, ErrNotStarted) || errors.Is(err, ErrNotFound) {
				t.Errorf("StreamFile(%s) through %s = %v, want ErrUnfollowable and ErrNotStarted, never started", cmd, tt.name, err)
			}
		})
	}
}
