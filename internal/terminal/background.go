package terminal

import (
	"bytes"
	"context"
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

// pollEvery is how long a wait for an answer goes before it looks whether
// it's been ended.
const pollEvery = 10 * time.Millisecond

// closed reports whether done is closed; a nil done never is.
func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// Background asks the terminal out is its background colour, in, a
// terminal whose foreground the process is in, set to take keys only while
// it waits for the answer, as a view that prints and exits asks it: no key
// is read after, and no bracketed paste set. It's false where the terminal
// gave no colour, or isn't asked, being no terminal or in the background.
// What's typed meanwhile is read with the answer, and dropped. ctx ending
// ends the wait, the terminal put back.
func Background(ctx context.Context, in, out *os.File) (ink.RGB, bool, error) {
	if !IsTerminal(in) || !Foreground(in) {
		return ink.RGB{}, false, nil
	}
	return background(ctx, in, out)
}

// background is Background of a terminal in whose foreground the process
// is.
func background(ctx context.Context, in, out *os.File) (ink.RGB, bool, error) {
	restore, err := keysMode(in)
	if err != nil {
		return ink.RGB{}, false, err
	}
	bg, ok, _ := askBackground(int(in.Fd()), out, ctx.Done())
	return bg, ok, restore()
}

// askBackground asks the terminal out is its background colour and reads
// its answers from fd, set to take keys, until it answers DA1 or AskWithin
// passes, each read waiting no longer than the time left. It's the colour,
// false where the terminal gave none, and every byte read, keys typed
// meanwhile among the answers, for the keys' decoder to read.
func askBackground(fd int, out *os.File, done <-chan struct{}) (ink.RGB, bool, []byte) {
	if _, err := out.WriteString(backgroundQuery); err != nil {
		return ink.RGB{}, false, nil
	}
	got := readAnswers(fd, time.Now().Add(AskWithin), done)
	bg, ok := ParseAnswer(got)
	return bg, ok, got
}

// readAnswers reads from fd until DA1's answer is in, deadline passes or
// done, where it's set, is closed, which it's looked at every pollEvery.
func readAnswers(fd int, deadline time.Time, done <-chan struct{}) []byte {
	var got []byte
	buf := make([]byte, 256)
	for !hasDA1(got) && !closed(done) {
		left := min(time.Until(deadline), pollEvery)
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

// hasDA1 reports whether b holds a whole answer to DA1, "\x1b[?…c".
func hasDA1(b []byte) bool {
	_, rest, ok := bytes.Cut(b, []byte("\x1b[?"))
	return ok && bytes.IndexByte(rest, 'c') >= 0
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
