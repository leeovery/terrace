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
// set to take them one at a time, bracketed paste on. One goroutine owns
// the reads, and queues the keys for another to give, so a key is stamped
// when it's read, however long the view takes to take the one before.
// Pause, Resume, Flush and Close are called from the one goroutine that
// draws the view.
type Keys struct {
	in *os.File
	// out is the terminal bracketed paste is set on, nil for none.
	out *os.File
	c   chan Key
	dec Decoder
	// queue is the keys read and not yet given; queued says it has some.
	mu     sync.Mutex
	queue  []Key
	queued chan struct{}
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
	k := &Keys{in: in, out: out, c: make(chan Key), restore: restore, set: true, answered: make(chan struct{})}
	if ask == AskBackground {
		k.bg, k.bgOK, k.read = askBackground(int(in.Fd()), out)
	} else {
		k.answer()
	}
	if err := k.paste(pasteOn); err != nil {
		return nil, errors.Join(err, restore())
	}
	k.start()
	return k, nil
}

// paste sets bracketed paste on or off at the terminal, where there's one
// to set it on.
func (k *Keys) paste(mode []byte) error {
	if k.out == nil {
		return nil
	}
	_, err := k.out.Write(mode)
	return err
}

// C is the keys as they're typed.
func (k *Keys) C() <-chan Key { return k.c }

// Background is the terminal's background colour, as it answered when the
// keys were opened; false where it gave none, or wasn't asked.
func (k *Keys) Background() (ink.RGB, bool) { return k.bg, k.bgOK }

// answer marks the terminal's answer to DA1 read.
func (k *Keys) answer() { k.answeredOnce.Do(func() { close(k.answered) }) }

// start starts the goroutines that read keys and give them.
func (k *Keys) start() {
	k.stop, k.drain = make(chan struct{}), make(chan struct{})
	if k.queued == nil {
		k.queued = make(chan struct{}, 1)
	}
	fd, stop, drain, read := int(k.in.Fd()), k.stop, k.drain, k.read
	k.read = nil
	k.done.Go(func() { k.reading(fd, stop, read) })
	k.done.Go(func() { k.giving(stop, drain) })
}

// halt stops the goroutines that read keys and give them, where they
// run, and waits for them. A terminal asked its background that hasn't answered yet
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
// first, and queues them: each read waits a tenth of a second at most, so
// a stop is seen within one, and a read that gets nothing is a pause.
func (k *Keys) reading(fd int, stop <-chan struct{}, read []byte) {
	k.push(stamped(k.decode(read)))
	buf := make([]byte, 256)
	for {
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
			k.push(stamped(k.decode(buf[:n])))
		default:
			k.push(stamped(k.dec.Idle()))
		}
	}
}

// stamped is the keys of one read, each marked as read now, and as part of
// a burst where the read held more than one.
func stamped(keys []Key) []Key {
	now := time.Now()
	for i := range keys {
		keys[i].At, keys[i].Burst = now, len(keys) > 1
	}
	return keys
}

// push queues keys to be given.
func (k *Keys) push(keys []Key) {
	if len(keys) == 0 {
		return
	}
	k.mu.Lock()
	k.queue = append(k.queue, keys...)
	k.mu.Unlock()
	select {
	case k.queued <- struct{}{}:
	default:
	}
}

// pop is the next key queued, false where none is.
func (k *Keys) pop() (Key, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.queue) == 0 {
		return Key{}, false
	}
	key := k.queue[0]
	k.queue = k.queue[1:]
	return key, true
}

// giving gives the keys queued, in order, until stopped. Once drain is
// closed, keys are dropped rather than given.
func (k *Keys) giving(stop, drain <-chan struct{}) {
	for {
		key, ok := k.pop()
		if !ok {
			select {
			case <-k.queued:
				continue
			case <-stop:
				return
			}
		}
		select {
		case k.c <- key:
		case <-drain:
		case <-stop:
			return
		}
	}
}

// fread is FREAD, as sys/fcntl.h has it: TIOCFLUSH's word for the input.
const fread = 0x1

// Flush throws away every key typed so far: those read and not yet taken,
// the one being given among them, and those the terminal holds unread. A
// view flushes as it draws a question, so no key typed before it can
// answer it (decision 38).
func (k *Keys) Flush() error {
	if k.stop == nil {
		return nil
	}
	k.halt()
	k.mu.Lock()
	k.queue = nil
	k.mu.Unlock()
	k.dec.reset()
	err := unix.IoctlSetPointerInt(int(k.in.Fd()), unix.TIOCFLUSH, fread)
	k.start()
	return err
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

// Pause puts the terminal back as it was, the reads stopped and bracketed
// paste off, as a Ctrl-Z does before the process stops.
func (k *Keys) Pause() error {
	k.halt()
	if !k.set {
		return nil
	}
	k.set = false
	return errors.Join(k.paste(pasteOff), k.restore())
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
	if err := k.paste(pasteOn); err != nil {
		return err
	}
	k.start()
	return nil
}

// Close stops reading keys, waits for the reader, and puts the terminal
// back as it was where its mode is still set.
func (k *Keys) Close() error {
	k.once.Do(func() { k.err = k.Pause() })
	return k.err
}
