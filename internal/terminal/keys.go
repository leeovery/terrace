package terminal

import (
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/ink"
)

// Keys reads the keys typed at a terminal while a view is up, the terminal
// set to take them one at a time, and gives the person's Ctrl-Z. One
// goroutine owns the reads. Suspend and Close are called from the one
// goroutine that draws the view.
type Keys struct {
	in      *os.File
	c       chan Key
	stops   chan os.Signal
	restore func() error
	dec     Decoder
	// early is what the terminal sent while the background was asked,
	// after its answer: keys typed then.
	early []byte
	bg    ink.RGB
	bgOK  bool

	stop chan struct{}
	done sync.WaitGroup
	once sync.Once
	err  error
}

// Ask is what a terminal is asked as its keys are opened.
type Ask uint8

// What a terminal is asked: nothing, as a dumb one or one with no colour
// is, or its background.
const (
	AskNothing Ask = iota
	AskBackground
)

// OpenKeys sets in, a terminal whose foreground the process is in, to take
// keys, and reads them until Close. Asked its background, it asks it
// first, out being the terminal, with in already set so the answer is
// never echoed, and whatever of the answer comes late is read and dropped
// with the keys.
func OpenKeys(in, out *os.File, ask Ask) (*Keys, error) {
	if !IsTerminal(in) {
		return nil, ErrNotTerminal
	}
	if !Foreground(in) {
		return nil, ErrBackground
	}
	restore, err := keysMode(in)
	if err != nil {
		return nil, err
	}
	k := &Keys{in: in, c: make(chan Key), stops: make(chan os.Signal, 1), restore: restore}
	if ask == AskBackground {
		k.bg, k.bgOK, k.early = askBackground(int(in.Fd()), out)
	}
	signal.Notify(k.stops, syscall.SIGTSTP)
	k.start()
	return k, nil
}

// C is the keys as they're typed.
func (k *Keys) C() <-chan Key { return k.c }

// Stops are the person's Ctrl-Z, each to be answered with Suspend.
func (k *Keys) Stops() <-chan os.Signal { return k.stops }

// Background is the terminal's background colour, as it answered when the
// keys were opened; false where it gave none, or wasn't asked.
func (k *Keys) Background() (ink.RGB, bool) { return k.bg, k.bgOK }

// start starts the goroutine that reads keys.
func (k *Keys) start() {
	k.stop = make(chan struct{})
	fd, stop, early := int(k.in.Fd()), k.stop, k.early
	k.early = nil
	k.done.Go(func() { k.read(fd, stop, early) })
}

// halt stops the goroutine that reads keys, where one is reading, and
// waits for it.
func (k *Keys) halt() {
	if k.stop == nil {
		return
	}
	close(k.stop)
	k.done.Wait()
	k.stop = nil
}

// read reads keys from fd until stopped or the terminal fails: each read
// waits a tenth of a second at most, so a stop is seen within one, and a
// read that gets nothing is a pause, which completes a lone Esc.
func (k *Keys) read(fd int, stop <-chan struct{}, early []byte) {
	keys := k.dec.Feed(early)
	buf := make([]byte, 256)
	for {
		for _, key := range keys {
			select {
			case k.c <- key:
			case <-stop:
				return
			}
		}
		select {
		case <-stop:
			return
		default:
		}
		n, err := unix.Read(fd, buf)
		switch {
		case err != nil && !errors.Is(err, unix.EINTR) && !errors.Is(err, unix.EAGAIN):
			return
		case n > 0:
			keys = k.dec.Feed(buf[:n])
		default:
			keys = k.dec.Idle()
		}
	}
}

// Suspend answers a Ctrl-Z: it puts the terminal back as it was and stops
// the process, as Ctrl-Z would have, then once the process is continued
// sets the terminal to take keys again. The view erases its block before
// and draws it again after.
func (k *Keys) Suspend() error {
	k.halt()
	if err := k.restore(); err != nil {
		return err
	}
	// SIGSTOP, which can't be caught, rather than SIGTSTP, which this process
	// is notified of and wouldn't stop it.
	if err := unix.Kill(unix.Getpid(), unix.SIGSTOP); err != nil {
		return err
	}
	restore, err := keysMode(k.in)
	if err != nil {
		return err
	}
	k.restore = restore
	k.start()
	return nil
}

// Close stops reading keys, waits for the reader, stops taking Ctrl-Z, and
// puts the terminal back as it was.
func (k *Keys) Close() error {
	k.once.Do(func() {
		signal.Stop(k.stops)
		k.halt()
		k.err = k.restore()
	})
	return k.err
}
