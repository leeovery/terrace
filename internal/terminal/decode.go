package terminal

import "unicode/utf8"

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

// longestSequence is the most an escape sequence is carried for: one
// longer is no answer a terminal gives, and is dropped.
const longestSequence = 256

// Decoder reads the keys a terminal sends, a read at a time: Ctrl-C, Esc,
// Enter and characters. An escape sequence, as an arrow sends or a late
// answer to the background query, is dropped whole, carried over to the
// next read where a read ends inside one, so none of its bytes is ever
// taken for a key. Esc is a lone ESC with nothing after it.
type Decoder struct {
	pending []byte
}

// Feed is the keys in b, read after whatever the last read left.
func (d *Decoder) Feed(b []byte) []Key {
	buf := append(d.pending, b...)
	d.pending = nil
	var keys []Key
	for len(buf) > 0 {
		n, whole := next(buf)
		if !whole {
			if len(buf) <= longestSequence {
				d.pending = append([]byte(nil), buf...)
			}
			break
		}
		if k, ok := keyOf(buf[:n]); ok {
			keys = append(keys, k)
		}
		buf = buf[n:]
	}
	return keys
}

// Idle is the keys a pause in what the terminal sends completes: a lone
// ESC, with nothing after it, is Esc.
func (d *Decoder) Idle() []Key {
	if len(d.pending) == 1 && d.pending[0] == 0x1b {
		d.pending = nil
		return []Key{{Kind: KeyEsc}}
	}
	return nil
}

// next is how many bytes the key or sequence b starts with takes, and
// whether b holds it whole.
func next(b []byte) (int, bool) {
	switch c := b[0]; {
	case c == 0x1b:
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
// to its terminator, an SS3 and its byte, or ESC and one byte.
func sequence(b []byte) (int, bool) {
	if len(b) < 2 {
		return 0, false
	}
	switch b[1] {
	case '[':
		for i := 2; i < len(b); i++ {
			if b[i] >= 0x40 && b[i] <= 0x7e {
				return i + 1, true
			}
		}
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(b); i++ {
			if b[i] == 0x07 {
				return i + 1, true
			}
			if b[i] == 0x1b && i+1 < len(b) && b[i+1] == '\\' {
				return i + 2, true
			}
		}
	case 'O':
		if len(b) >= 3 {
			return 3, true
		}
	default:
		return 2, true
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
	case c == 0x1b, c < 0x20, c == 0x7f:
		return Key{}, false
	}
	r, _ := utf8.DecodeRune(b)
	return Key{Rune: r}, true
}
