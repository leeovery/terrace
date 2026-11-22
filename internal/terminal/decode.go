package terminal

import (
	"bytes"
	"time"
	"unicode/utf8"
)

// Key is a key typed at the terminal.
type Key struct {
	// Rune is the character typed, zero for a key that's none.
	Rune rune
	Kind KeyKind
	// At is when the key was read: a view throws away a key read before
	// the question it would answer was drawn (decision 38).
	At time.Time
	// Burst is whether the key came in one read with others, as a paste
	// the terminal doesn't bracket does: a key no one pressed alone, which
	// answers nothing (decision 38).
	Burst bool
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

// The bytes the decoder reads by, and the most it carries over for a
// sequence: one longer is no answer a terminal gives, and is dropped to
// its end.
const (
	esc             = 0x1b
	bel             = 0x07
	longestSequence = 256
)

// The marks a terminal sets bracketed paste on and off with, and puts
// around what's pasted (xterm's mode 2004).
var (
	pasteOn    = []byte("\x1b[?2004h")
	pasteOff   = []byte("\x1b[?2004l")
	pasteStart = []byte("\x1b[200~")
	pasteEnd   = []byte("\x1b[201~")
)

// Decoder reads the keys a terminal sends, a read at a time: Ctrl-C, Esc,
// Enter and characters. An escape sequence, as an arrow sends or an answer
// to the background query, is dropped whole, carried over to the next read
// where a read ends inside one, so none of its bytes is taken for a key:
// past longestSequence, the rest of it is dropped to its end. A control
// character inside a sequence ends it, and is read as the key it is; ESC
// ESC is Esc, then a sequence. A pause in what the terminal sends ends a
// lone ESC as Esc; a sequence left unfinished waits for its end. What a
// bracketed paste holds is dropped whole: no key is in it.
type Decoder struct {
	pending []byte
	// skipping is the introducer of the sequence being dropped to its end,
	// past longestSequence: '[' for a CSI, or a string's; zero for none.
	skipping byte
	// pasting is whether the bytes read are a bracketed paste's.
	pasting bool
	// answered is whether a device-attributes answer (DA1) has been read.
	answered bool
}

// Feed is the keys in b, read after whatever the last read left.
func (d *Decoder) Feed(b []byte) []Key {
	buf := append(d.pending, b...)
	d.pending = nil
	var keys []Key
	for len(buf) > 0 {
		if d.pasting || d.skipping != 0 {
			buf = d.drop(buf)
			continue
		}
		n, whole := next(buf)
		if !whole && len(buf) > longestSequence {
			d.skipping, buf = buf[1], buf[2:]
			continue
		}
		if !whole {
			d.pending = append([]byte(nil), buf...)
			break
		}
		seq := buf[:n]
		if k, ok := keyOf(seq); ok {
			keys = append(keys, k)
		}
		d.answered = d.answered || isDA1(seq)
		d.pasting = bytes.Equal(seq, pasteStart)
		buf = buf[n:]
	}
	return keys
}

// drop is buf past what a bracketed paste, or a sequence being dropped,
// still holds: the bytes up to its end, which may come in a later read.
func (d *Decoder) drop(buf []byte) []byte {
	if d.pasting {
		if _, rest, ended := bytes.Cut(buf, pasteEnd); ended {
			d.pasting = false
			return rest
		}
		keep := min(len(buf), len(pasteEnd)-1)
		d.pending = append([]byte(nil), buf[len(buf)-keep:]...)
		return nil
	}
	for i, c := range buf {
		switch {
		case d.skipping == '[' && c >= 0x40 && c <= 0x7e, d.skipping != '[' && c == bel:
			d.skipping = 0
			return buf[i+1:]
		case d.skipping != '[' && c == esc && i+1 == len(buf):
			d.pending = []byte{esc}
			return nil
		case d.skipping != '[' && c == esc && buf[i+1] == '\\':
			d.skipping = 0
			return buf[i+2:]
		case c < 0x20:
			d.skipping = 0
			return buf[i:]
		}
	}
	return nil
}

// Idle is the keys a pause in what the terminal sends completes: a lone
// ESC is Esc. Anything else unfinished waits for the rest of it.
func (d *Decoder) Idle() []Key {
	if len(d.pending) != 1 || d.pending[0] != esc || d.pasting || d.skipping != 0 {
		return nil
	}
	d.pending = nil
	return []Key{{Kind: KeyEsc}}
}

// reset forgets what's carried over from the reads so far: a sequence or
// a paste left unfinished, its end thrown away.
func (d *Decoder) reset() {
	d.pending, d.skipping, d.pasting = nil, 0, false
}

// Answered reports whether the terminal's answer to DA1 has been read.
func (d *Decoder) Answered() bool { return d.answered }

// next is how many bytes the key or sequence b starts with takes, and
// whether b holds it whole.
func next(b []byte) (int, bool) {
	switch c := b[0]; {
	case c == esc:
		return sequence(b)
	case c < utf8.RuneSelf:
		return 1, true
	case !utf8.FullRune(b):
		return 0, false
	}
	_, size := utf8.DecodeRune(b)
	return size, true
}

// sequence is how many bytes the escape sequence b starts with takes, and
// whether b holds it whole: a CSI to its final byte, an OSC or other string
// to its terminator, an SS3 and its byte, or ESC and one byte. ESC before
// another ESC or a control character is a lone ESC, Esc.
func sequence(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch c := b[1]; {
	case c < 0x20:
		return 1, true
	case c == '[':
		return csi(b)
	case c == ']', c == 'P', c == '_', c == '^', c == 'X':
		return str(b)
	case c == 'O':
		if len(b) < 3 {
			return 0, false
		}
		if b[2] < 0x20 {
			return 2, true
		}
		return 3, true
	}
	return 2, true
}

// csi is how many bytes the CSI b starts with takes: to its final byte, or
// to the control character or ESC that cuts it short.
func csi(b []byte) (int, bool) {
	for i := 2; i < len(b); i++ {
		switch c := b[i]; {
		case c < 0x20:
			return i, true
		case c >= 0x40 && c <= 0x7e:
			return i + 1, true
		}
	}
	return 0, false
}

// str is how many bytes the string sequence b starts with takes: to BEL or
// ST, its terminators, or to the control character or ESC that cuts it
// short.
func str(b []byte) (int, bool) {
	for i := 2; i < len(b); i++ {
		switch c := b[i]; {
		case c == bel:
			return i + 1, true
		case c == esc && i+1 == len(b):
			return 0, false
		case c == esc && b[i+1] == '\\':
			return i + 2, true
		case c < 0x20:
			return i, true
		}
	}
	return 0, false
}

// keyOf is the key b, a whole key or sequence, is, false for one a view
// doesn't take.
func keyOf(b []byte) (Key, bool) {
	switch c := b[0]; {
	case c == 0x03:
		return Key{Kind: KeyCtrlC}, true
	case c == '\r' || c == '\n':
		return Key{Kind: KeyEnter}, true
	case c == esc && len(b) == 1:
		return Key{Kind: KeyEsc}, true
	case c == esc, c < 0x20, c == 0x7f:
		return Key{}, false
	}
	r, _ := utf8.DecodeRune(b)
	return Key{Rune: r}, true
}

// isDA1 reports whether b, a whole sequence, is an answer to DA1:
// "\x1b[?…c".
func isDA1(b []byte) bool {
	return bytes.HasPrefix(b, []byte("\x1b[?")) && b[len(b)-1] == 'c'
}
