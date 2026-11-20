package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// endPoll is how long a run's file is waited on for a write before its
// reader looks whether the run's group has ended.
const endPoll = 50 * time.Millisecond

// FileOutput is where a streamed run's output goes through a file: the
// child writes both its streams to File, which the run reads as it grows,
// handing what it reads to Out.
type FileOutput struct {
	// File is a regular file, open to write and to append, the child
	// writes both its streams to, in the order it writes them. A file,
	// unlike a pipe, never loses its reader, so the child runs on whatever
	// happens to terrace. The run reads it by its name, which must still
	// name it, from where it ends when StreamFile is called, until the
	// run's group has ended, then to its end: a process that leaves the
	// group yet keeps the file, as a hook's daemon in a session of its own,
	// writes outside what's read once the group has ended. The caller
	// closes it once the run has ended.
	File *os.File
	// Out gets what the child writes to File, in the order written, as it's
	// written, though up to a few milliseconds behind where a pipe would
	// hand it over; nil drops it. It's written from a goroutine of the
	// run's own, which nothing else writes it on, alongside OnStart. A
	// writer that blocks holds up the run's end, but never the child. Its
	// first error stops it being written, and is the run's, an
	// ErrFollowFailed.
	Out io.Writer
	// OnStart and OnInterrupt are as Output's.
	OnStart     func(Started)
	OnInterrupt func()
}

// StreamFile runs cmd as Stream does, but for its output, which the child
// writes to out.File, and which is read as the file grows, from where it
// ends as StreamFile is called until what's left of the run's group has
// ended, then to the file's end.
// A File it can't stream through (Followable), or can't watch, is
// ErrUnfollowable and ErrNotStarted: nothing ran. Output it couldn't follow
// or hand over is ErrFollowFailed, beside the run's own error.
func (x Exec) StreamFile(ctx context.Context, cmd Command, out FileOutput) (Ending, error) {
	if err := startable(ctx, cmd); err != nil {
		return Ending{}, err
	}
	from, err := openAtEnd(out.File)
	if err != nil {
		return Ending{}, unfollowable(cmd, err)
	}
	defer func() { _ = from.Close() }() // only read
	written, err := watchWrites(from)
	if err != nil {
		return Ending{}, unfollowable(cmd, err)
	}
	defer func() { _ = written.close() }() // a watch, nothing written
	to := out.Out
	if to == nil {
		to = io.Discard
	}
	return x.run(ctx, cmd, tail{file: out.File, from: from, to: to, wait: written.wait}, hooks{out.OnStart, out.OnInterrupt}, Grace)
}

// Followable is nil where a run can stream through f: a regular file, open
// to write and to append, that its name still opens. Else it's why not, an
// ErrUnfollowable.
func Followable(f *os.File) error {
	r, err := openAtEnd(f)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnfollowable, err)
	}
	return r.Close()
}

// unfollowable is the error of a run of cmd given a file it can't stream
// through, as err says.
func unfollowable(cmd Command, err error) error {
	return fmt.Errorf("%s: %w: %w: %w", cmd.Name, ErrNotStarted, ErrUnfollowable, err)
}

// openAtEnd opens f, the file a child is to write to, to read from where
// it ends: f must be appendable, and its name still name it.
func openAtEnd(f *os.File) (*os.File, error) {
	info, err := appendable(f)
	if err != nil {
		return nil, err
	}
	r, err := os.Open(f.Name())
	if err != nil {
		return nil, err
	}
	opened, err := r.Stat()
	if err == nil && !os.SameFile(info, opened) {
		err = fmt.Errorf("%s names another file than the one given", f.Name())
	}
	if err == nil {
		_, err = r.Seek(0, io.SeekEnd)
	}
	if err != nil {
		_ = r.Close() // only read
		return nil, err
	}
	return r, nil
}

// appendable is f's info where f is a regular file open to write and to
// append, else why it isn't. One open to write from its start would write
// over what an earlier phase of the run wrote there, never growing past
// where the run reads from, so the run would read none of it, and never
// know.
func appendable(f *os.File) (os.FileInfo, error) {
	if f == nil {
		return nil, errors.New("no file to write to")
	}
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a regular file", f.Name())
	}
	flags, err := statusFlags(f)
	if err != nil {
		return nil, err
	}
	if access := flags & syscall.O_ACCMODE; flags&syscall.O_APPEND == 0 || access != syscall.O_WRONLY && access != syscall.O_RDWR {
		return nil, fmt.Errorf("%s isn't open to write and to append", f.Name())
	}
	return info, nil
}

// statusFlags are the flags f is open with, as fcntl gives them.
func statusFlags(f *os.File) (uintptr, error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	var flags uintptr
	var errno syscall.Errno
	err = conn.Control(func(fd uintptr) {
		flags, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFL, 0)
	})
	if err == nil && errno != 0 {
		err = errno
	}
	if err != nil {
		return 0, fmt.Errorf("read the flags %s is open with: %w", f.Name(), err)
	}
	return flags, nil
}

// writes watches a file for writes, through a kqueue of its own: a regular
// file is always ready to read, so only a watch of the file itself wakes
// its reader as it's written. macOS posts a write to the watch up to a few
// milliseconds after it, though the data can be read at once: a pipe's
// reader wakes within a tenth of one.
type writes struct {
	kq int
	// events takes the one event a wait returns.
	events []syscall.Kevent_t
}

// watchWrites watches f for writes, from now on.
func watchWrites(f *os.File) (writes, error) {
	kq, err := syscall.Kqueue()
	if err != nil {
		return writes{}, fmt.Errorf("watch %s: %w", f.Name(), err)
	}
	syscall.CloseOnExec(kq)
	var watchErr error
	conn, err := f.SyscallConn()
	if err == nil {
		err = conn.Control(func(fd uintptr) {
			var change syscall.Kevent_t
			syscall.SetKevent(&change, int(fd), syscall.EVFILT_VNODE, syscall.EV_ADD|syscall.EV_CLEAR)
			change.Fflags = syscall.NOTE_WRITE | syscall.NOTE_EXTEND
			_, watchErr = syscall.Kevent(kq, []syscall.Kevent_t{change}, nil, nil)
		})
	}
	if err := errors.Join(err, watchErr); err != nil {
		_ = syscall.Close(kq) // never watched anything
		return writes{}, fmt.Errorf("watch %s: %w", f.Name(), err)
	}
	return writes{kq: kq, events: make([]syscall.Kevent_t, 1)}, nil
}

// wait returns once the file has been written since the last wait, at once
// where it has been, or once d has passed.
func (w writes) wait(d time.Duration) error {
	timeout := syscall.NsecToTimespec(d.Nanoseconds())
	_, err := syscall.Kevent(w.kq, nil, w.events, &timeout)
	if errors.Is(err, syscall.EINTR) {
		return nil // woken early: the reader reads again, and waits again
	}
	return err
}

func (w writes) close() error { return syscall.Close(w.kq) }

// tail is a run's output through the file the child writes to, read as it
// grows.
type tail struct {
	// file is the child's stdout and stderr, and from the file read from
	// where the child's output begins.
	file *os.File
	from io.Reader
	to   io.Writer
	// wait returns once the file is written, or the time it's given has
	// passed: writes.wait, a kqueue's wait, which no bubble's clock drives.
	wait func(time.Duration) error
}

func (t tail) wire(c *exec.Cmd) {
	c.Stdout, c.Stderr = t.file, t.file
}

// follow hands t.to what the child writes to its file as it's written,
// until ended closes, then what's left of it, to the file's end. A wait
// that fails costs nothing of the output: the file is read every endPoll
// from then on, and the wait's error is kept for the run's.
func (t tail) follow(ended <-chan struct{}) error {
	buf := make([]byte, 32<<10)
	wait := t.wait
	var waitErr error
	for {
		select {
		case <-ended:
			return followFailed(waitErr, t.read(buf))
		default:
		}
		if err := t.read(buf); err != nil {
			return followFailed(waitErr, err)
		}
		if err := wait(endPoll); err != nil {
			waitErr = fmt.Errorf("watch the output: %w", err)
			wait = sleep
		}
	}
}

// read hands t.to what the file holds past where it was last read, to its
// end, through buf.
func (t tail) read(buf []byte) error {
	for {
		n, err := t.from.Read(buf)
		if n > 0 {
			if _, werr := t.to.Write(buf[:n]); werr != nil {
				return fmt.Errorf("hand over the output: %w", werr)
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return fmt.Errorf("read the output: %w", err)
		}
	}
}

// followFailed is nil where none of errs is set, else an ErrFollowFailed
// holding those that are.
func followFailed(errs ...error) error {
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("%w: %w", ErrFollowFailed, err)
	}
	return nil
}

// sleep waits d, whatever's written meanwhile.
func sleep(d time.Duration) error {
	time.Sleep(d)
	return nil
}
