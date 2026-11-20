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
	fd := int(f.Fd())
	was, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, ErrNotTerminal
	}
	t := *was
	t.Lflag &^= unix.ICANON | unix.ECHO | unix.IEXTEN
	t.Lflag |= unix.NOFLSH
	t.Iflag &^= unix.IXON
	t.Cc[unix.VINTR] = vdisable
	t.Cc[unix.VQUIT] = vdisable
	t.Cc[unix.VMIN] = 0
	t.Cc[unix.VTIME] = 1
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &t); err != nil {
		return nil, err
	}
	return func() error { return unix.IoctlSetTermios(fd, unix.TIOCSETA, was) }, nil
}
