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
// set to take them one at a time, bracketed paste on where it's asked
// anything. One goroutine owns the reads, and queues the keys for another
// to give, so a key is stamped when it's read, however long the view takes
// to take the one before. Pause, Resume, Fence and Close are called from
// the one goroutine that draws the view.
type Keys struct {
	in *os.File
	// out is the terminal that's asked DA1 and set to bracketed paste.
	out *os.File
	ask Ask
	c   chan Key
	dec Decoder
	// mu guards the queue, the keys read and not yet given, which queued
	// says has some, and the fence and the counts it's judged by.
	mu     sync.Mutex
	queue  []Key
	queued chan struct{}
	// asked is how many DA1s the terminal was sent, and answers how many
	// answers to them were read; answered is told of each answer.
	asked, answers int
	answered       chan struct{}
	// fence, where it's not zero, is the count of answers that takes the
	// question's fence down, which drops every key read meanwhile; it
	// stands until fenceEnds at most.
	fence     int
	fenceEnds time.Time
	// restore puts the terminal back, where set says its mode is set;
	// closed is whether it's put back for good.
	restore func() error
	set     bool
	closed  bool
	// read is what the terminal sent while the background was asked: its
	// answers, and keys typed meanwhile, for the decoder to read first.
	read []byte
	bg   ink.RGB
	bgOK bool

	stop  chan struct{}
	drain chan struct{}
	done  sync.WaitGroup
	once  sync.Once
	err   error
}

// Ask is what a terminal is asked while its keys are read.
type Ask uint8

// What a terminal is asked: nothing, as a dumb one is, which isn't set to
// bracketed paste either; its device attributes alone, as each question's
// fence; or its background too, as the keys are opened.
const (
	AskNothing Ask = iota
	AskAttributes
	AskBackground
)

// da1 asks a terminal its device attributes, which every terminal answers
// once it has drawn what it was sent before.
const da1 = "\x1b[c"

// FenceWithin is how long a question's fence stands at most, where the
// terminal doesn't answer.
const FenceWithin = time.Second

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
	k := newKeys(in, out, ask, restore)
	if err := k.open(); err != nil {
		return nil, errors.Join(err, restore())
	}
	return k, nil
}

// newKeys is the keys of in, set to take them, which restore puts back.
func newKeys(in, out *os.File, ask Ask, restore func() error) *Keys {
	return &Keys{in: in, out: out, ask: ask, c: make(chan Key), queued: make(chan struct{}, 1),
		answered: make(chan struct{}, 1), restore: restore, set: true}
}

// open asks the terminal what it's asked as its keys are opened, sets
// bracketed paste on, and starts reading keys.
func (k *Keys) open() error {
	if k.ask == AskBackground {
		k.asked = 1
		k.bg, k.bgOK, k.read = askBackground(int(k.in.Fd()), k.out, nil)
	}
	if err := k.paste(pasteOn); err != nil {
		return err
	}
	k.start()
	return nil
}

// asks reports whether the terminal is asked anything.
func (k *Keys) asks() bool { return k.out != nil && k.ask != AskNothing }

// paste sets bracketed paste on or off at a terminal that's asked anything.
func (k *Keys) paste(mode []byte) error {
	if !k.asks() {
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

// start starts the goroutines that read keys and give them.
func (k *Keys) start() {
	k.stop, k.drain = make(chan struct{}), make(chan struct{})
	fd, stop, drain, read := int(k.in.Fd()), k.stop, k.drain, k.read
	k.read = nil
	k.done.Go(func() { k.reading(fd, stop, read) })
	k.done.Go(func() { k.giving(stop, drain) })
}

// halt stops the goroutines that read keys and give them, where they
// run, and waits for them. A terminal that hasn't answered every DA1 it
// was sent is given until AskWithin to, its keys dropped meanwhile, so an
// answer is read here rather than echoed once the terminal is put back.
func (k *Keys) halt() {
	if k.stop == nil {
		return
	}
	close(k.drain)
	k.awaitAnswers()
	close(k.stop)
	k.done.Wait()
	k.stop = nil
}

// awaitAnswers waits, AskWithin at most, until the terminal has answered
// every DA1 it was sent.
func (k *Keys) awaitAnswers() {
	timeout := time.After(AskWithin)
	for !k.allAnswered() {
		select {
		case <-k.answered:
		case <-timeout:
			return
		}
	}
}

func (k *Keys) allAnswered() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.answers >= k.asked
}

// reading reads keys from fd until stopped or the terminal fails, read
// first, and queues them: each read waits a tenth of a second at most, so
// a stop is seen within one, and a read that gets nothing is a pause.
func (k *Keys) reading(fd int, stop <-chan struct{}, read []byte) {
	if len(read) > 0 {
		k.take(k.dec.Feed(read))
	}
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
			k.take(k.dec.Feed(buf[:n]))
		default:
			k.take(k.dec.Idle())
		}
	}
}

// take queues the keys of one read, each stamped as read now, or drops
// them where the question's fence stood as it came: an answer to DA1 in
// it, or the fence's time running out, takes the fence down for the reads
// after it.
func (k *Keys) take(keys []Key) {
	now := time.Now()
	k.mu.Lock()
	fenced := k.fence != 0
	if n := k.dec.Answers(); n > k.answers {
		k.answers = n
		tell(k.answered)
	}
	if fenced && (k.answers >= k.fence || !now.Before(k.fenceEnds)) {
		k.fence = 0
	}
	if !fenced {
		for i := range keys {
			keys[i].At = now
		}
		k.queue = append(k.queue, keys...)
	}
	k.mu.Unlock()
	if !fenced && len(keys) > 0 {
		tell(k.queued)
	}
}

// tell tells c, which holds one word, that something happened.
func tell(c chan struct{}) {
	select {
	case c <- struct{}{}:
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

// Fence throws away every key typed before the question a view has just
// drawn could be seen (decision 38): the keys queued, and every key read
// until the terminal answers the DA1 sent now, which it does only once it
// has drawn the question, its input coming in order; or, where it gives
// no answer, until FenceWithin passes. A terminal that's asked nothing has
// every key typed so far flushed instead. The one key being given as it's
// called was read before it.
func (k *Keys) Fence() error {
	if k.stop == nil {
		return nil
	}
	if !k.asks() {
		return k.flush()
	}
	k.mu.Lock()
	k.queue = nil
	k.asked++
	k.fence, k.fenceEnds = k.asked, time.Now().Add(FenceWithin)
	k.mu.Unlock()
	_, err := k.out.WriteString(da1)
	return err
}

// flush throws away every key typed so far: those read and not yet taken
// and those the terminal holds unread. What the decoder carries over is
// kept, so the tail of a sequence or a paste read in part is dropped with
// it.
func (k *Keys) flush() error {
	k.halt()
	k.mu.Lock()
	k.queue = nil
	k.mu.Unlock()
	err := k.flushTerminal()
	k.start()
	return err
}

// fread is FREAD, as sys/fcntl.h has it: TIOCFLUSH's word for the input.
const fread = 0x1

// flushTerminal throws away what the terminal holds unread.
func (k *Keys) flushTerminal() error {
	return unix.IoctlSetPointerInt(int(k.in.Fd()), unix.TIOCFLUSH, fread)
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

// Back sets the terminal to take keys again, and reads them, where they
// aren't and the process is in its foreground: once it's brought back
// there after it was continued in the background, where Resume, as the
// process was continued, set nothing. It reports whether it did.
func (k *Keys) Back() (bool, error) {
	if k.set || k.closed || !Foreground(k.in) {
		return false, nil
	}
	err := k.Resume()
	return err == nil, err
}

// Close stops reading keys, waits for the reader, and puts the terminal
// back as it was where its mode is still set, for good.
func (k *Keys) Close() error {
	k.once.Do(func() {
		k.closed = true
		k.err = k.Pause()
	})
	return k.err
}
