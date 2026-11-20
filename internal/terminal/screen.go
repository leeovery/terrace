package terminal

import (
	"os"

	"github.com/leeovery/terrace/internal/ink"
)

// Screen is a terminal as a run's view draws on it: its output's size, and
// the keys typed at its input.
type Screen struct {
	In, Out *os.File
}

// KeySource gives the keys typed at a terminal, and the person's Ctrl-Z,
// until it's closed, which puts the terminal back.
type KeySource interface {
	C() <-chan Key
	Stops() <-chan os.Signal
	// Suspend answers a Ctrl-Z: the terminal put back, the process stopped
	// until continued, then the terminal set to take keys again.
	Suspend() error
	// Background is the terminal's background, as it answered when asked
	// at the keys' opening; false where it gave none, or wasn't asked.
	Background() (ink.RGB, bool)
	Close() error
}

// Size is the output's columns and rows, zero where it gives none.
func (s Screen) Size() (cols, rows int) { return Size(s.Out) }

// OpenKeys reads the keys typed at the input until closed, asking the
// terminal what ask says first.
func (s Screen) OpenKeys(ask Ask) (KeySource, error) {
	k, err := OpenKeys(s.In, s.Out, ask)
	if err != nil {
		return nil, err
	}
	return k, nil
}
