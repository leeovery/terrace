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

// askBackground asks the terminal out is its background colour and reads
// its answers from fd, set to take keys, until it answers DA1 or AskWithin
// passes, each read waiting no longer than the time left. It's the colour,
// false where the terminal gave none, and what came after DA1's answer:
// keys typed meanwhile.
func askBackground(fd int, out *os.File) (ink.RGB, bool, []byte) {
	if _, err := out.WriteString(backgroundQuery); err != nil {
		return ink.RGB{}, false, nil
	}
	got := readAnswers(fd, time.Now().Add(AskWithin))
	bg, ok := ParseAnswer(got)
	return bg, ok, afterDA1(got)
}

// readAnswers reads from fd until DA1's answer is in or deadline passes.
func readAnswers(fd int, deadline time.Time) []byte {
	var got []byte
	buf := make([]byte, 256)
	for afterDA1(got) == nil {
		left := time.Until(deadline)
		if left <= 0 {
			break
		}
		ready, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, int(left.Milliseconds())+1)
		if err != nil && !errors.Is(err, unix.EINTR) {
			break
		}
		if ready == 0 {
			continue
		}
		n, err := unix.Read(fd, buf)
		if err != nil && !errors.Is(err, unix.EINTR) && !errors.Is(err, unix.EAGAIN) {
			break
		}
		got = append(got, buf[:max(n, 0)]...)
	}
	return got
}

// afterDA1 is what follows DA1's answer, "\x1b[?…c", in b; nil where b
// holds no whole answer.
func afterDA1(b []byte) []byte {
	_, rest, ok := bytes.Cut(b, []byte("\x1b[?"))
	if !ok {
		return nil
	}
	_, after, ok := bytes.Cut(rest, []byte("c"))
	if !ok {
		return nil
	}
	return append([]byte{}, after...)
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
