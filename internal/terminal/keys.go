package terminal

import (
	"errors"
	"os"
	"sync"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/ink"
)

// Key is a key typed at the terminal.
type Key struct {
	// Rune is the character typed, zero for a key that's none.
	Rune rune
	Kind KeyKind
}

// KeyKind is what a key is.
type KeyKind uint8

// The kinds of key a view reads.
const (
	KeyRune KeyKind = iota
	KeyCtrlC
	KeyEsc
	KeyEnter
)

// Decode reads the keys in b, as one read from a terminal gives them:
// Ctrl-C, Esc alone, Enter, and characters. An escape sequence, as an
// arrow key sends or a terminal's late answer to a query, is dropped
// whole.
func Decode(b []byte) []Key {
	var keys []Key
	for len(b) > 0 {
		switch c := b[0]; {
		case c == 0x03:
			keys = append(keys, Key{Kind: KeyCtrlC})
			b = b[1:]
		case c == 0x1b && len(b) == 1:
			keys = append(keys, Key{Kind: KeyEsc})
			b = b[1:]
		case c == 0x1b:
			b = b[ink.EscapeLength(string(b)):]
		case c == '\r' || c == '\n':
			keys = append(keys, Key{Kind: KeyEnter})
			b = b[1:]
		case c < 0x20 || c == 0x7f:
			b = b[1:]
		default:
			r, size := utf8.DecodeRune(b)
			keys = append(keys, Key{Rune: r})
			b = b[size:]
		}
	}
	return keys
}

// Keys reads the keys typed at a terminal while a view is up, the terminal
// set to take them one at a time. One goroutine owns the read, and Close
// stops it, waits for it, and puts the terminal back.
type Keys struct {
	c       chan Key
	stop    chan struct{}
	done    sync.WaitGroup
	restore func() error
	once    sync.Once
	err     error
}

// OpenKeys sets in to take keys, and reads them until Close.
func OpenKeys(in *os.File) (*Keys, error) {
	restore, err := keysMode(in)
	if err != nil {
		return nil, err
	}
	k := &Keys{c: make(chan Key), stop: make(chan struct{}), restore: restore}
	fd := int(in.Fd())
	k.done.Go(func() { k.read(fd) })
	return k, nil
}

// C is the keys as they're typed.
func (k *Keys) C() <-chan Key { return k.c }

// read reads keys from fd until stopped or the terminal fails: each read
// waits a tenth of a second at most, so a stop is seen within one.
func (k *Keys) read(fd int) {
	buf := make([]byte, 256)
	for {
		select {
		case <-k.stop:
			return
		default:
		}
		n, err := unix.Read(fd, buf)
		if err != nil && !errors.Is(err, unix.EINTR) && !errors.Is(err, unix.EAGAIN) {
			return
		}
		for _, key := range Decode(buf[:max(n, 0)]) {
			select {
			case k.c <- key:
			case <-k.stop:
				return
			}
		}
	}
}

// Close stops reading keys, waits for the reader, and puts the terminal
// back as it was.
func (k *Keys) Close() error {
	k.once.Do(func() {
		close(k.stop)
		k.done.Wait()
		k.err = k.restore()
	})
	return k.err
}
