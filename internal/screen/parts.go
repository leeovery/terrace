package screen

import (
	"github.com/leeovery/terrace/internal/ink"
)

// Key is a key and what it does, in a key line.
type Key struct {
	Key, Does string
}

// keyGap parts a key line's keys.
const keyGap = "   "

// KeyLine is keys laid out as a view's last row, width wide, from column
// 1: each key bold in the accent, what it does faint, three spaces
// between. Short of room, the keys drop names go first, in its order, then
// the rest from the right; the last, quit, always stays.
func KeyLine(width int, keys []Key, drop ...string) ink.Row {
	keys = append([]Key(nil), keys...)
	order := make([]string, 0, len(keys)+len(drop))
	order = append(order, drop...)
	for i := len(keys) - 2; i >= 0; i-- {
		order = append(order, keys[i].Key)
	}
	for _, k := range order {
		if ink.SpansWidth(keySpans(keys)) <= width-2 {
			break
		}
		keys = without(keys, k)
	}
	var row ink.Row
	row.Run(1, keySpans(keys)...)
	return row
}

// without is keys less the one k names, but for the last, which stays.
func without(keys []Key, k string) []Key {
	for i, key := range keys[:max(len(keys)-1, 0)] {
		if key.Key == k {
			return append(keys[:i:i], keys[i+1:]...)
		}
	}
	return keys
}

func keySpans(keys []Key) []ink.Span {
	var out []ink.Span
	for i, k := range keys {
		if i > 0 {
			out = append(out, ink.S(keyGap, ink.Plain))
		}
		out = append(out, ink.S(k.Key, ink.AccentBold), ink.S(" ", ink.Plain), ink.S(k.Does, ink.Faint))
	}
	return out
}
