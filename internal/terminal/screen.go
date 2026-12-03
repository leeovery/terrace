package terminal

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/leeovery/terrace/internal/ink"
)

// Screen is a terminal as a run's view draws on it: its output's size and
// whether the process is in its foreground, the keys typed at its input,
// and the person's Ctrl-Z.
type Screen struct {
	In, Out *os.File
}

// KeySource gives the keys typed at a terminal until it's closed, which
// puts the terminal back.
type KeySource interface {
	Pauser
	C() <-chan Key
	// Fence throws away every key typed before the question just drawn
	// could be seen.
	Fence() error
	// Background is the terminal's background, as it answered when asked
	// at the keys' opening; false where it gave none, or wasn't asked.
	Background() (ink.RGB, bool)
	Close() error
}

// StopSource gives the person's Ctrl-Z to a view until it's released.
type StopSource interface {
	C() <-chan os.Signal
	// Suspend answers a Ctrl-Z, keys put back around the stop; nil keys,
	// none are read. It's ErrHungUp where the terminal is gone once the
	// process is continued.
	Suspend(keys Pauser) error
	Release()
}

// Size is the output's columns and rows, zero where it gives none.
func (s Screen) Size() (cols, rows int) { return Size(s.Out) }

// Foreground reports whether the process is in the output's foreground.
func (s Screen) Foreground() bool { return Foreground(s.Out) }

// OpenKeys reads the keys typed at the input until closed, asking the
// terminal what ask says first.
func (s Screen) OpenKeys(ask Ask) (KeySource, error) {
	k, err := OpenKeys(s.In, s.Out, ask)
	if err != nil {
		return nil, err
	}
	return k, nil
}

// Background is the terminal's background colour, asked alone, as a view
// that prints and exits asks it; false where it gave none.
func (s Screen) Background(ctx context.Context) (ink.RGB, bool, error) {
	return Background(ctx, s.In, s.Out)
}

// Hush sets the input so what's typed at it isn't echoed or held for a
// line, until it's closed (Hush).
func (s Screen) Hush() Hushing { return Hush(s.In) }

// Hushing is a terminal hushed until it's closed, which puts it back.
type Hushing interface {
	Pauser
	Close() error
}

// TakeStops makes the person's Ctrl-Z the view's until released; nil where
// the process started with it ignored.
func (s Screen) TakeStops() StopSource {
	if st := TakeStops(s.Out); st != nil {
		return st
	}
	return nil
}

// Resizes tells of each change to the terminal's size until stopped.
func (Screen) Resizes() (<-chan os.Signal, func()) {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGWINCH)
	return c, func() { signal.Stop(c) }
}
