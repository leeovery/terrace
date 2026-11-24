// Package screentest is the capture tool for the full-screen views
// (design/terminal-ui.md, "Testing"): it drives a real view, every seam it
// reads faked by its caller, as the surface does, through the keys a
// fixture names, and gives the frame it draws. It is test support: only
// tests import it, so it is never linked into the binary.
package screentest

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/terminal"
)

// Fixture is how a frame is reached: the terminal's size, the moment it's
// drawn at, and the keys pressed, by name, each once the frame before it
// is drawn.
type Fixture struct {
	Size screen.Size
	Now  time.Time
	Keys []string
}

// keys are the keys a fixture names by more than their character.
var keys = map[string]terminal.KeyKind{
	"↑": terminal.KeyUp, "↓": terminal.KeyDown, "←": terminal.KeyLeft, "→": terminal.KeyRight,
	"⏎": terminal.KeyEnter, "esc": terminal.KeyEsc, "ctrl-c": terminal.KeyCtrlC, "⌫": terminal.KeyBackspace,
}

// Key is the key name names: an arrow, ⏎, esc, ctrl-c or ⌫, else the one
// character it is.
func Key(name string) (terminal.Key, error) {
	if k, ok := keys[name]; ok {
		return terminal.Key{Kind: k}, nil
	}
	if r := []rune(name); len(r) == 1 {
		return terminal.Key{Rune: r[0]}, nil
	}
	return terminal.Key{}, fmt.Errorf("no key is named %q", name)
}

// Keys are each of names as Key reads it.
func Keys(names ...string) ([]terminal.Key, error) {
	out := make([]terminal.Key, len(names))
	for i, n := range names {
		k, err := Key(n)
		if err != nil {
			return nil, err
		}
		out[i] = k
	}
	return out, nil
}

// Capture draws v as the surface would at f's size and moment, each of
// f's keys pressed once the frame before it is drawn, and is the last
// frame drawn as the terminal shows it, in pal, a line a row. A view done
// before its last key is an error.
func Capture(ctx context.Context, v screen.View, f Fixture, pal ink.Palette) (string, error) {
	rows := drawn(v, f)
	ks, err := Keys(f.Keys...)
	if err != nil {
		return "", err
	}
	for i, k := range ks {
		k.At = f.Now
		done, err := v.Key(ctx, k)
		if err != nil {
			return "", fmt.Errorf("key %s: %w", f.Keys[i], err)
		}
		if done {
			return "", fmt.Errorf("the view was done at key %s", f.Keys[i])
		}
		rows = drawn(v, f)
	}
	return ANSI(rows, pal), nil
}

// drawn is v's frame at f's size and moment, on the screen from that
// moment, as the surface puts it there.
func drawn(v screen.View, f Fixture) []ink.Row {
	rows := v.Draw(f.Size, f.Now)
	if sv, ok := v.(screen.ShownView); ok {
		sv.Shown(f.Now)
	}
	return rows
}

// ANSI is rows as a frame keeps them: each as the terminal draws it in
// pal, a line a row.
func ANSI(rows []ink.Row, pal ink.Palette) string {
	lines := make([]string, len(rows))
	for i := range rows {
		lines[i] = rows[i].Encode(pal)
	}
	return strings.Join(lines, "\n")
}
