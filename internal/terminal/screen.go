package terminal

import (
	"os"

	"github.com/leeovery/terrace/internal/ink"
)

// Screen is a terminal as a run's view draws on it: its output's size and
// background, and the keys typed at its input.
type Screen struct {
	In, Out *os.File
}

// KeySource gives the keys typed at a terminal until it's closed, which
// puts the terminal back.
type KeySource interface {
	C() <-chan Key
	Close() error
}

// Size is the output's columns and rows, zero where it gives none.
func (s Screen) Size() (cols, rows int) { return Size(s.Out) }

// Background is the terminal's background colour, false where it gave none.
func (s Screen) Background() (ink.RGB, bool) { return Background(s.In, s.Out, AskWithin) }

// OpenKeys reads the keys typed at the input until closed.
func (s Screen) OpenKeys() (KeySource, error) { return OpenKeys(s.In) }
