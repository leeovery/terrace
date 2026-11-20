package terminal

import (
	"errors"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/ink"
)

// Keys reads the keys typed at a terminal while a view is up, the terminal
// set to take them one at a time. One goroutine owns the reads. Pause,
// Resume and Close are called from the one goroutine that draws the view.
type Keys struct {
	in  *os.File
	c   chan Key
	dec Decoder
	// restore puts the terminal back, where set says its mode is set.
	restore func() error
	set     bool
	// read is what the terminal sent while the background was asked: its
	// answers, and keys typed meanwhile, for the decoder to read first.
	read []byte
	bg   ink.RGB
	bgOK bool
	// answered is closed once the terminal's answer to DA1 is read, or
	// where none was asked for.
	answered     chan struct{}
	answeredOnce sync.Once

	stop  chan struct{}
	drain chan struct{}
	done  sync.WaitGroup
	once  sync.Once
	err   error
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
	k := &Keys{in: in, c: make(chan Key), restore: restore, set: true, answered: make(chan struct{})}
	if ask == AskBackground {
		k.bg, k.bgOK, k.read = askBackground(int(in.Fd()), out)
	} else {
		k.answer()
	}
	k.start()
	return k, nil
}

// C is the keys as they're typed.
func (k *Keys) C() <-chan Key { return k.c }

// Background is the terminal's background colour, as it answered when the
// keys were opened; false where it gave none, or wasn't asked.
func (k *Keys) Background() (ink.RGB, bool) { return k.bg, k.bgOK }

// answer marks the terminal's answer to DA1 read.
func (k *Keys) answer() { k.answeredOnce.Do(func() { close(k.answered) }) }

// start starts the goroutine that reads keys.
func (k *Keys) start() {
	k.stop, k.drain = make(chan struct{}), make(chan struct{})
	fd, stop, drain, read := int(k.in.Fd()), k.stop, k.drain, k.read
	k.read = nil
	k.done.Go(func() { k.reading(fd, stop, drain, read) })
}

// halt stops the goroutine that reads keys, where one is reading, and
// waits for it. A terminal asked its background that hasn't answered yet
// is given until AskWithin to, its keys dropped meanwhile, so the answer
// is read here rather than echoed once the terminal is put back.
func (k *Keys) halt() {
	if k.stop == nil {
		return
	}
	close(k.drain)
	select {
	case <-k.answered:
	case <-time.After(AskWithin):
		k.answer()
	}
	close(k.stop)
	k.done.Wait()
	k.stop = nil
}

// reading reads keys from fd until stopped or the terminal fails, read
// first: each read waits a tenth of a second at most, so a stop is seen
// within one, and a read that gets nothing is a pause. Once drain is
// closed, keys are dropped rather than given.
func (k *Keys) reading(fd int, stop, drain <-chan struct{}, read []byte) {
	keys := stamped(k.decode(read))
	buf := make([]byte, 256)
	for {
		for _, key := range keys {
			select {
			case k.c <- key:
			case <-drain:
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
			keys = stamped(k.decode(buf[:n]))
		default:
			keys = stamped(k.dec.Idle())
		}
	}
}

// stamped is keys, each marked as read now.
func stamped(keys []Key) []Key {
	now := time.Now()
	for i := range keys {
		keys[i].At = now
	}
	return keys
}

// decode is the keys in b, the terminal's answer to DA1 marked as read
// where it's among them.
func (k *Keys) decode(b []byte) []Key {
	keys := k.dec.Feed(b)
	if k.dec.Answered() {
		k.answer()
	}
	return keys
}

// Pause puts the terminal back as it was, the reads stopped, as a Ctrl-Z
// does before the process stops.
func (k *Keys) Pause() error {
	k.halt()
	if !k.set {
		return nil
	}
	k.set = false
	return k.restore()
}

// Resume sets the terminal to take keys again once the process is
// continued, and reads them, where the process is in its foreground: a
// process continued in the background, as bg or kill continue it, would
// be stopped again for touching the terminal, and reads no keys.
func (k *Keys) Resume() error {
	if k.set || !Foreground(k.in) {
		return nil
	}
	restore, err := keysMode(k.in)
	if err != nil {
		return err
	}
	k.restore, k.set = restore, true
	k.start()
	return nil
}

// Close stops reading keys, waits for the reader, and puts the terminal
// back as it was where its mode is still set.
func (k *Keys) Close() error {
	k.once.Do(func() { k.err = k.Pause() })
	return k.err
}
