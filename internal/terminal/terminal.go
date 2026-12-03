// Package terminal is the one place terrace asks a terminal anything:
// whether a stream is one, its size, its background colour, and the keys
// typed at it while a run's view is up. Everything after is handed the
// answers.
package terminal

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether f is a terminal: whether the system gives its
// terminal settings, as isatty does on macOS.
func IsTerminal(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TIOCGETA)
	return err == nil
}

// Size is f's columns and rows, zero for each where it gives none.
func Size(f *os.File) (cols, rows int) {
	ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0
	}
	return int(ws.Col), int(ws.Row)
}

// Foreground reports whether the process is in f's foreground process
// group: a process in the background never asks the terminal anything,
// nor changes its settings, which would stop it.
func Foreground(f *os.File) bool {
	pgrp, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCGPGRP)
	return err == nil && pgrp == syscall.Getpgrp()
}

// vdisable switches a terminal's control character off: macOS's
// _POSIX_VDISABLE, which x/sys doesn't name.
const vdisable = 0xff

// ErrNotTerminal is returned for keys asked of a file that's no terminal.
var ErrNotTerminal = errors.New("not a terminal")

// ErrBackground is returned for keys asked of a terminal whose foreground
// the process isn't in.
var ErrBackground = errors.New("the process is in the terminal's background")

// keysMode sets f to take keys one at a time as they're typed: no echo, no
// line editing, and Ctrl-C a key rather than an interrupt. Ctrl-\, and the
// extended keys Ctrl-T, Ctrl-O and Ctrl-V, are switched off, so none can
// end the view or write over it, and so is Ctrl-S, so nothing can freeze
// it. Ctrl-Z still suspends, and doesn't flush what's waiting to be read. A
// read waits a tenth of a second at most, so the one that reads keys can be
// stopped. It's the function that puts f back.
func keysMode(f *os.File) (func() error, error) {
	return setMode(f, func(t *unix.Termios) {
		quiet(t)
		t.Cc[unix.VINTR] = vdisable
		t.Cc[unix.VQUIT] = vdisable
		t.Cc[unix.VMIN] = 0
		t.Cc[unix.VTIME] = 1
	})
}

// quietMode sets f so nothing typed at it moves what's drawn while no keys
// are read (quiet): Ctrl-C still interrupts, and Ctrl-\ still quits, so a
// command that hangs can be ended. It's the function that puts f back.
func quietMode(f *os.File) (func() error, error) { return setMode(f, quiet) }

// quiet sets t to neither echo what's typed nor hold it for a line, and
// switches off the extended keys Ctrl-T, Ctrl-O and Ctrl-V, and Ctrl-S, so
// none can write over what's drawn or freeze it. Ctrl-C, Ctrl-\ and Ctrl-Z
// still signal; none flushes what's waiting to be written or read.
func quiet(t *unix.Termios) {
	t.Lflag &^= unix.ICANON | unix.ECHO | unix.IEXTEN
	t.Lflag |= unix.NOFLSH
	t.Iflag &^= unix.IXON
}

// setMode sets f's mode as set changes it, and is the function that puts
// it back.
func setMode(f *os.File, set func(*unix.Termios)) (func() error, error) {
	fd := int(f.Fd())
	was, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, ErrNotTerminal
	}
	t := *was
	set(&t)
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &t); err != nil {
		return nil, err
	}
	return func() error { return unix.IoctlSetTermios(fd, unix.TIOCSETA, was) }, nil
}

// Hushed is a terminal set by Hush until it's closed: paused, as Ctrl-Z
// stops the process, and resumed once it's continued, as a view's keys
// are. Pause, Resume, Back and Close are called from the one goroutine
// that draws.
type Hushed struct {
	in      *os.File
	restore func() error
	closed  bool
}

// Hush sets in so what's typed at it is neither echoed nor held for a line
// while a live block is drawn and no keys are read (quietMode): an Enter
// echoed would move the cursor, and the block's next frame would start a
// row low. Ctrl-C still interrupts. Where in is no terminal, or the
// process isn't in its foreground, nothing is set, and closing it puts
// nothing back.
func Hush(in *os.File) *Hushed {
	h := &Hushed{in: in}
	_ = h.Resume() // a terminal that can't be hushed is drawn on as it stands
	return h
}

// Pause puts the terminal back as Hush found it.
func (h *Hushed) Pause() error {
	if h.restore == nil {
		return nil
	}
	restore := h.restore
	h.restore = nil
	return restore()
}

// Resume hushes the terminal again, where the process is in its
// foreground: one continued in the background would be stopped again for
// touching it.
func (h *Hushed) Resume() error {
	if !h.unset() {
		return nil
	}
	restore, err := quietMode(h.in)
	if err != nil {
		return err
	}
	h.restore = restore
	return nil
}

// Back hushes the terminal where it isn't, and the process is in its
// foreground: once it's brought back there, after it was continued in the
// background or started there. It reports whether it did.
func (h *Hushed) Back() (bool, error) {
	if !h.unset() {
		return false, nil
	}
	err := h.Resume()
	return err == nil, err
}

// unset reports whether the terminal can be hushed, and isn't: it's a
// terminal, the process is in its foreground, and the hush isn't closed.
func (h *Hushed) unset() bool {
	return h.restore == nil && !h.closed && IsTerminal(h.in) && Foreground(h.in)
}

// Close puts the terminal back, for good.
func (h *Hushed) Close() error {
	h.closed = true
	return h.Pause()
}
