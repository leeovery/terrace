package terminal

import (
	"io"
	"os"
	"testing"
	"time"
)

// reader is keys read from tty, as OpenKeys reads them asked ask, writing
// what the terminal is sent to a pipe the test reads from out.
func reader(t *testing.T, tty *os.File, ask Ask) (k *Keys, out *os.File) {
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
	k = newKeys(tty, w, ask, restore)
	if err := k.open(); err != nil {
		t.Fatal(err)
	}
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

// noKeySince checks k gives no key read since at for a while: the one
// being given as at passed, read before it, the view drops itself.
func noKeySince(t *testing.T, k *Keys, at time.Time) {
	t.Helper()
	timeout := time.After(300 * time.Millisecond)
	for {
		select {
		case got := <-k.C():
			if !got.At.Before(at) {
				t.Errorf("came %+v, want no key read since %v", got, at)
			}
		case <-timeout:
			return
		}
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

// written is the next n bytes written to out.
func written(t *testing.T, out *os.File, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := io.ReadFull(out, buf); err != nil {
		t.Fatal(err)
	}
	return string(buf)
}

// A key is stamped when it's read, never when the view takes it: the keys
// typed while the view is busy with the one before queue, each stamped as
// it came (decision 38).
func TestAKeyIsStampedWhenItsReadNotWhenTaken(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty, AskAttributes)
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

// The fence drops every key typed before the terminal answers the DA1 it
// sends, which the terminal does only once it has drawn the question: the
// keys queued, and those read until the answer. A key typed after the
// answer comes (decision 38).
func TestTheFenceDropsEveryKeyUntilTheTerminalAnswers(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, out := reader(t, tty, AskAttributes)
	defer func() { _ = k.Close() }() // the test's own pty
	written(t, out, len(pasteOn))
	typeAlone(t, other, "x")
	fenced := time.Now()
	if err := k.Fence(); err != nil {
		t.Fatal(err)
	}
	if got := written(t, out, len(da1)); got != da1 {
		t.Errorf("the fence sent %q, want DA1, %q", got, da1)
	}
	typeAlone(t, other, "y")
	noKeySince(t, k, fenced)
	typeAlone(t, other, "\x1b[?62;22c")
	typeAlone(t, other, "a")
	if got := given(t, k); got.Rune != 'a' || got.Burst {
		t.Errorf("after the answer came %+v, want a alone", got)
	}
	noKey(t, k)
}

// A fence the terminal never answers stands for FenceWithin, then lets
// keys through.
func TestAFenceNeverAnsweredStandsForFenceWithin(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty, AskAttributes)
	defer func() { _ = k.Close() }() // the test's own pty
	fenced := time.Now()
	if err := k.Fence(); err != nil {
		t.Fatal(err)
	}
	typeAlone(t, other, "y")
	noKey(t, k)
	time.Sleep(time.Until(fenced.Add(FenceWithin + 200*time.Millisecond)))
	typeAlone(t, other, "a")
	if got := given(t, k); got.Rune != 'a' {
		t.Errorf("once the fence's time ran out came %q, want a", got.Rune)
	}
}

// A terminal asked nothing, a dumb one, has no fence: every key typed
// before the question is flushed instead, read and queued, or held by the
// terminal unread. A key typed after it comes.
func TestADumbTerminalsKeysAreFlushedAtTheQuestion(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty, AskNothing)
	defer func() { _ = k.Close() }() // the test's own pty
	typeAlone(t, other, "x")
	typeAlone(t, other, "y")
	if err := k.Fence(); err != nil {
		t.Fatal(err)
	}
	typeAlone(t, other, "a")
	if got := given(t, k); got.Rune != 'a' {
		t.Errorf("after the flush came %q, want a, typed after it", got.Rune)
	}
	noKey(t, k)
}

// The flush's own half throws away what the terminal holds unread: a key
// typed while the reads are stopped never comes once they start again.
func TestTheFlushThrowsAwayWhatTheTerminalHoldsUnread(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		flushed bool
	}{
		{"flushed", true},
		{"not flushed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tty, other := pty(t)
			k, _ := reader(t, tty, AskNothing)
			defer func() { _ = k.Close() }() // the test's own pty
			k.halt()
			typeAlone(t, other, "x")
			if tt.flushed {
				if err := k.flushTerminal(); err != nil {
					t.Fatal(err)
				}
			}
			k.start()
			if tt.flushed {
				noKey(t, k)
				return
			}
			if got := given(t, k); got.Rune != 'x' {
				t.Errorf("unflushed came %q, want x", got.Rune)
			}
		})
	}
}

// A flush keeps what the decoder carries over: the tail of a sequence or
// paste read in part before it is dropped with it, never read as keys;
// and one whose end the flush threw away ends after a second's quiet.
func TestAFlushKeepsWhatTheDecoderCarries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, head, tail string
	}{
		{"an OSC 11 answer", "\x1b]11;rgb:1a1a/1a1a/1a1", "a\x1b\\"},
		{"an OSC 11 answer, then DA1's", "\x1b]11;rgb:1a1a/1a1a/1a1", "a\x1b\\\x1b[?62;22c"},
		{"a bracketed paste", "\x1b[200~echo something long and pasted, then dat", "a\x1b[201~"},
		{"a bracketed paste whose end is lost", "\x1b[200~echo something long and pasted", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tty, other := pty(t)
			k, _ := reader(t, tty, AskNothing)
			defer func() { _ = k.Close() }() // the test's own pty
			typeAlone(t, other, tt.head)
			if err := k.Fence(); err != nil {
				t.Fatal(err)
			}
			if tt.tail == "" {
				time.Sleep(quietPauses*100*time.Millisecond + 300*time.Millisecond)
			}
			typeAlone(t, other, tt.tail)
			noKey(t, k)
			typeAlone(t, other, "d")
			if got := given(t, k); got.Rune != 'd' || got.Burst {
				t.Errorf("after the tail came %+v, want d alone", got)
			}
		})
	}
}

// The keys of one read that holds more than one, as a paste the terminal
// doesn't bracket arrives, are a burst; a key read alone isn't.
func TestTheKeysOfOneReadAreABurst(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	k, _ := reader(t, tty, AskAttributes)
	defer func() { _ = k.Close() }() // the test's own pty
	typeAlone(t, other, "ab")
	for _, want := range []rune{'a', 'b'} {
		if got := given(t, k); got.Rune != want || !got.Burst {
			t.Errorf("came %+v, want %q marked a burst", got, want)
		}
	}
	typeAlone(t, other, "\x1b[200~see the plan\x1b[201~a\x1b[201~")
	if got := given(t, k); got.Rune != 'a' || !got.Burst {
		t.Errorf("from a paste holding its own end came %+v, want a marked a burst", got)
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
	k, out := reader(t, tty, AskAttributes)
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

// A dumb terminal, asked nothing, is never set to bracketed paste, nor put
// back from it.
func TestADumbTerminalIsNeverSetToBracketedPaste(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	k, out := reader(t, tty, AskNothing)
	if err := k.Close(); err != nil {
		t.Fatal(err)
	}
	const mark = "end"
	if _, err := k.out.WriteString(mark); err != nil {
		t.Fatal(err)
	}
	if got := written(t, out, len(mark)); got != mark {
		t.Errorf("the dumb terminal was sent %q, want nothing", got)
	}
}
