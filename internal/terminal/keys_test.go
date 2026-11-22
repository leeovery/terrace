package terminal

import (
	"io"
	"os"
	"testing"
	"time"
)

// reader is keys read from tty, as OpenKeys reads them, writing bracketed
// paste's switch to a pipe the test reads from out.
func reader(t *testing.T, tty *os.File) (k *Keys, out *os.File) {
	t.Helper()
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Close(), w.Close() })
	k = &Keys{in: tty, out: w, c: make(chan Key), restore: restore, set: true, answered: make(chan struct{})}
	k.answer()
	if err := k.paste(pasteOn); err != nil {
		t.Fatal(err)
	}
	k.start()
	return k, r
}

// given is the next key k gives, failing where none comes.
func given(t *testing.T, k *Keys) Key {
	t.Helper()
	select {
	case got := <-k.C():
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("no key came")
		return Key{}
	}
}

// noKey checks k gives no key for a while.
func noKey(t *testing.T, k *Keys) {
	t.Helper()
	select {
	case got := <-k.C():
		t.Errorf("came %+v, want no key", got)
	case <-time.After(300 * time.Millisecond):
	}
}

// typeAlone types s at the terminal, then waits long enough for it to be
// read alone.
func typeAlone(t *testing.T, other *os.File, s string) {
	t.Helper()
	if _, err := other.WriteString(s); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
}

// A key is stamped when it's read, never when the view takes it: the keys
// typed while the view is busy with the one before queue, each stamped as
// it came (decision 38).
func TestAKeyIsStampedWhenItsReadNotWhenTaken(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty)
	defer func() { _ = k.Close() }() // the test's own pty
	typeAlone(t, other, "x")
	typeAlone(t, other, "a")
	taken := time.Now()
	for _, want := range []rune{'x', 'a'} {
		if got := given(t, k); got.Rune != want || !got.At.Before(taken) {
			t.Errorf("came %q read at %v, want %q stamped before it was taken at %v", got.Rune, got.At, want, taken)
		}
	}
}

// Flush throws away every key typed before it: read and queued, being
// given, or held by the terminal unread. A key typed after it comes.
func TestFlushThrowsAwayEveryKeyTypedBeforeIt(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty)
	defer func() { _ = k.Close() }() // the test's own pty
	typeAlone(t, other, "x")
	typeAlone(t, other, "y")
	if err := k.Flush(); err != nil {
		t.Fatal(err)
	}
	typeAlone(t, other, "a")
	if got := given(t, k); got.Rune != 'a' {
		t.Errorf("after the flush came %q, want a, typed after it", got.Rune)
	}
	noKey(t, k)
}

// The keys of one read that holds more than one, as a paste the terminal
// doesn't bracket arrives, are a burst; a key read alone isn't.
func TestTheKeysOfOneReadAreABurst(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty)
	defer func() { _ = k.Close() }() // the test's own pty
	typeAlone(t, other, "ab")
	for _, want := range []rune{'a', 'b'} {
		if got := given(t, k); got.Rune != want || !got.Burst {
			t.Errorf("came %+v, want %q marked a burst", got, want)
		}
	}
	typeAlone(t, other, "c")
	if got := given(t, k); got.Rune != 'c' || got.Burst {
		t.Errorf("came %+v, want c alone", got)
	}
}

// Bracketed paste is on while keys are read: set as they're opened, and
// off as they're closed, as Pause puts it off, so the terminal is left as
// it was. What's pasted gives no key.
func TestBracketedPasteIsOnWhileKeysAreRead(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, out := reader(t, tty)
	if got := written(t, out, len(pasteOn)); got != string(pasteOn) {
		t.Errorf("as the keys opened, wrote %q, want %q", got, pasteOn)
	}
	typeAlone(t, other, "\x1b[200~cat notes.txt\r\x1b[201~")
	noKey(t, k)
	if err := k.Close(); err != nil {
		t.Fatal(err)
	}
	if got := written(t, out, len(pasteOff)); got != string(pasteOff) {
		t.Errorf("as the keys closed, wrote %q, want %q", got, pasteOff)
	}
}

// written is the next n bytes written to out.
func written(t *testing.T, out *os.File, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := io.ReadFull(out, buf); err != nil {
		t.Fatal(err)
	}
	return string(buf)
}
