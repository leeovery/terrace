package terminal

import (
	"bytes"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/ink"
)

// backgroundQuery asks a terminal its background colour (OSC 11), then its
// device attributes (DA1), which every terminal answers, so one that
// ignores OSC 11 is known as soon as it answers DA1.
const backgroundQuery = "\x1b]11;?\x07\x1b[c"

// AskWithin is how long terrace waits for a terminal's answer.
const AskWithin = 150 * time.Millisecond

// Background asks the terminal in and out are its background colour,
// waiting up to within, with in set to take the answer unechoed. It's false
// where the terminal gave none, where in or out isn't a terminal, and where
// the process is in the background. An answer that comes late is read by
// whatever reads keys next, which drops it.
func Background(in, out *os.File, within time.Duration) (ink.RGB, bool) {
	if !IsTerminal(out) || !Foreground(in) {
		return ink.RGB{}, false
	}
	restore, err := keysMode(in)
	if err != nil {
		return ink.RGB{}, false
	}
	defer func() { _ = restore() }() // a terminal that can't be put back has no better place to say so
	if _, err := out.WriteString(backgroundQuery); err != nil {
		return ink.RGB{}, false
	}
	return readBackground(int(in.Fd()), time.Now().Add(within))
}

// readBackground reads the terminal's answers from fd until it answers
// DA1 or deadline passes, and is the colour its OSC 11 answer gives.
func readBackground(fd int, deadline time.Time) (ink.RGB, bool) {
	var got []byte
	buf := make([]byte, 256)
	for time.Now().Before(deadline) {
		n, err := unix.Read(fd, buf)
		if err != nil && !errors.Is(err, unix.EINTR) && !errors.Is(err, unix.EAGAIN) {
			break
		}
		got = append(got, buf[:max(n, 0)]...)
		if bytes.Contains(got, []byte("\x1b[?")) && bytes.HasSuffix(bytes.TrimRight(got, "\x00"), []byte("c")) {
			break
		}
	}
	return ParseAnswer(got)
}

// ParseAnswer reads the background colour from a terminal's answers to
// the background query: the OSC 11 answer, ended by BEL or ST, wherever it
// sits among them.
func ParseAnswer(b []byte) (ink.RGB, bool) {
	_, rest, ok := bytes.Cut(b, []byte("\x1b]11;"))
	if !ok {
		return ink.RGB{}, false
	}
	end := bytes.IndexAny(rest, "\x07\x1b")
	if end < 0 {
		return ink.RGB{}, false
	}
	return ink.ParseBackground(string(rest[:end]))
}
