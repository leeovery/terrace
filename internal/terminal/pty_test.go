package terminal

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/leeovery/terrace/internal/ink"
)

// pty is a pseudo-terminal of the test's own: the terminal's side, which
// the view reads keys from, and the other, which plays the person and the
// terminal answering.
func pty(t *testing.T) (tty, other *os.File) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal to test with: %v", err)
	}
	other = os.NewFile(uintptr(fd), "ptmx")
	// The other side first: the terminal's side, closed first, would wait
	// for what it wrote to be read.
	t.Cleanup(func() {
		_ = other.Close() // the test's own pty
		if tty != nil {
			_ = tty.Close()
		}
	})
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		t.Fatal(err)
	}
	// The terminal's side is the ttys its minor number names, as ptsname
	// gives it on macOS: x/sys has no call for TIOCPTYGNAME's buffer.
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/ttys%03d", unix.Minor(uint64(st.Rdev))), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	return tty, other
}

// The keys' mode takes keys one at a time with no echo, Ctrl-C a key, and
// Ctrl-\ and the extended keys (Ctrl-T, Ctrl-O, Ctrl-V) switched off, so
// none can end the view or write over it, Ctrl-S switched off, so it can't
// freeze it, and Ctrl-Z flushing nothing; and it's put back as it was.
func TestKeysModeSwitchesOffWhatCouldBreakTheView(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	fd := int(tty.Fd())
	was, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	set, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if set.Lflag&(unix.ICANON|unix.ECHO|unix.IEXTEN) != 0 || set.Lflag&unix.NOFLSH == 0 {
		t.Errorf("lflag = %#x, want ICANON, ECHO and IEXTEN cleared, and NOFLSH set", set.Lflag)
	}
	if set.Iflag&unix.IXON != 0 {
		t.Errorf("iflag = %#x, want IXON cleared, so Ctrl-S can't freeze the view", set.Iflag)
	}
	if set.Cc[unix.VINTR] != vdisable || set.Cc[unix.VQUIT] != vdisable {
		t.Errorf("VINTR = %#x, VQUIT = %#x; want both switched off", set.Cc[unix.VINTR], set.Cc[unix.VQUIT])
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	back, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if back.Lflag != was.Lflag || back.Iflag != was.Iflag || back.Cc != was.Cc {
		t.Error("the terminal wasn't put back as it was")
	}
}

// Decision 85: the quiet mode a live block is drawn under, no keys read,
// echoes nothing typed, so an Enter can't move the cursor under the block,
// and holds nothing for a line; Ctrl-C still interrupts and Ctrl-\ still
// quits, so a command that hangs can be ended; the extended keys and
// Ctrl-S are switched off, and no signal flushes; and it's put back as it
// was.
func TestQuietModeEchoesNothingAndKeepsCtrlC(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	fd := int(tty.Fd())
	was, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	restore, err := quietMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	set, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if set.Lflag&(unix.ICANON|unix.ECHO|unix.IEXTEN) != 0 || set.Lflag&(unix.ISIG|unix.NOFLSH) != unix.ISIG|unix.NOFLSH {
		t.Errorf("lflag = %#x, want ICANON, ECHO and IEXTEN cleared, ISIG and NOFLSH set", set.Lflag)
	}
	if set.Iflag&unix.IXON != 0 || set.Cc[unix.VINTR] != was.Cc[unix.VINTR] || set.Cc[unix.VQUIT] != was.Cc[unix.VQUIT] {
		t.Errorf("iflag = %#x, VINTR = %#x, VQUIT = %#x; want IXON cleared, Ctrl-C and Ctrl-\\ kept", set.Iflag, set.Cc[unix.VINTR], set.Cc[unix.VQUIT])
	}

	if _, err := other.WriteString("x\r"); err != nil {
		t.Fatal(err)
	}
	if _, err := tty.WriteString("M"); err != nil {
		t.Fatal(err)
	}
	if got := written(t, other, 1); got != "M" {
		t.Errorf("typed x and Enter, the terminal showed %q before what was drawn, want nothing", got)
	}

	if err := restore(); err != nil {
		t.Fatal(err)
	}
	back, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if back.Lflag != was.Lflag || back.Iflag != was.Iflag || back.Cc != was.Cc {
		t.Error("the terminal wasn't put back as it was")
	}
}

// The background is asked with the terminal already set, and read until
// the terminal answers DA1, every byte kept for the keys' decoder, which
// drops the answers and keeps the keys typed among them: an answer never
// reaches the person's shell.
func TestTheBackgroundIsReadToDA1AndEveryByteKept(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restore() }() // the test's own pty
	if _, err := other.WriteString("a\x1b]11;rgb:f6f6/f2f2/eeee\x07b\x1b[?62;22cd"); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	bg, ok, read := askBackground(int(tty.Fd()), tty, nil)
	if took := time.Since(began); took >= AskWithin {
		t.Errorf("asking took %s, want it done as DA1 answered, well within %s", took, AskWithin)
	}
	if want := (ink.RGB{R: 0xf6, G: 0xf2, B: 0xee}); !ok || bg != want {
		t.Errorf("askBackground() = %v, %t; want %v", bg, ok, want)
	}
	var d Decoder
	if got, want := d.Feed(read), []Key{{Rune: 'a', Burst: true}, {Rune: 'b', Burst: true}, {Rune: 'd', Burst: true}}; !slices.Equal(got, want) || d.Answers() != 1 {
		t.Errorf("what was read decodes to %v, DA1 answered %d times; want %v, a burst, and answered once", got, d.Answers(), want)
	}
}

// A view that prints and exits asks the terminal its background alone: the
// terminal is set to take keys only while the answer is read, and put back
// as it was after, asked nothing more, no bracketed paste among it.
func TestTheBackgroundAskedAloneLeavesTheTerminalAsItWas(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	fd := int(tty.Fd())
	was, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.WriteString("\x1b]11;rgb:f6f6/f2f2/eeee\x07\x1b[?62;22c"); err != nil {
		t.Fatal(err)
	}

	bg, ok, err := background(t.Context(), tty, tty)

	if want := (ink.RGB{R: 0xf6, G: 0xf2, B: 0xee}); err != nil || !ok || bg != want {
		t.Errorf("background() = %v, %t, %v; want %v", bg, ok, err, want)
	}
	back, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	if back.Lflag != was.Lflag || back.Iflag != was.Iflag || back.Cc != was.Cc {
		t.Error("the terminal wasn't put back as it was")
	}
	if err := unix.SetNonblock(int(other.Fd()), true); err != nil {
		t.Fatal(err)
	}
	sent := make([]byte, 256)
	n, _ := other.Read(sent)
	// The answer, written before the terminal was set, comes back as its
	// echo ahead of the query.
	if got := string(sent[:max(n, 0)]); !strings.HasSuffix(got, backgroundQuery) || strings.Count(got, "\x1b[?") > 1 ||
		strings.Contains(got, string(pasteOn)) {
		t.Errorf("the terminal was sent %q, want the background's query alone, %q", got, backgroundQuery)
	}
}

// A terminal whose foreground the process isn't in, as a pty of the test's
// own, is asked nothing: it isn't set, and is sent nothing.
func TestTheBackgroundIsntAskedOutsideTheForeground(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	was, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}

	_, ok, err := Background(t.Context(), tty, tty)

	if ok || err != nil {
		t.Errorf("Background() = %t, %v; want no colour, and no error", ok, err)
	}
	if now, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA); err != nil || now.Lflag != was.Lflag {
		t.Errorf("the terminal was set, %v", err)
	}
	if err := unix.SetNonblock(int(other.Fd()), true); err != nil {
		t.Fatal(err)
	}
	if n, _ := other.Read(make([]byte, 64)); n > 0 {
		t.Errorf("the terminal was sent %d bytes, want none", n)
	}
}

// A background asked as its context ends waits no longer for the answer,
// and puts the terminal back.
func TestTheBackgroundsWaitEndsWithItsContext(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	was, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	began := time.Now()
	_, ok, err := background(ctx, tty, tty)

	if took := time.Since(began); ok || err != nil || took >= AskWithin {
		t.Errorf("background() = %t, %v after %s; want no colour, at once", ok, err, took)
	}
	if back, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA); err != nil || back.Lflag != was.Lflag || back.Cc != was.Cc {
		t.Errorf("the terminal wasn't put back as it was, %v", err)
	}
}

// A terminal that answers nothing is waited on no longer than AskWithin.
// The slack allows for a loaded machine under -race; it still tells
// AskWithin from a wait as long as FenceWithin.
func TestATerminalThatAnswersNothingIsWaitedOnNoLonger(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restore() }() // the test's own pty
	began := time.Now()
	got := readAnswers(int(tty.Fd()), began.Add(AskWithin), nil)
	if took := time.Since(began); took > AskWithin+400*time.Millisecond || len(got) > 0 {
		t.Errorf("read %q over %s, want nothing within %s", got, took, AskWithin)
	}
}

// The reader takes keys as they're typed: what came in while the
// background was asked first, a late answer split across reads dropped
// whole, and a lone Esc a key once nothing follows it. Each key is stamped
// with when it was read; one read with an answer, or with what one ran
// into or out of, is a burst.
func TestTheReaderTakesKeysAsTheyreTyped(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	k := newKeys(tty, nil, AskBackground, restore)
	k.asked, k.read = 1, []byte("a\x1b]11;rgb:")
	began := time.Now()
	k.start()
	defer func() { _ = k.Close() }() // the test's own pty
	next := func() Key {
		t.Helper()
		select {
		case key := <-k.C():
			if key.At.Before(began) || key.At.After(time.Now()) {
				t.Errorf("%v was stamped read at %v, want the moment it was read", key, key.At)
			}
			key.At = time.Time{}
			return key
		case <-time.After(2 * time.Second):
			t.Fatal("no key came")
			return Key{}
		}
	}
	if got := next(); got != (Key{Rune: 'a', Burst: true}) {
		t.Errorf("first came %v, want a, typed while the background was asked", got)
	}
	for _, write := range []string{"2e2e/3434/4040\x07\x1b[?62;2", "2cd"} {
		if _, err := other.WriteString(write); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := next(); got != (Key{Rune: 'd', Burst: true}) {
		t.Errorf("after the answers, split, came %v, want d in a burst", got)
	}
	if !k.allAnswered() {
		t.Error("the answer to DA1 read, it's not marked answered")
	}
	if _, err := other.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != (Key{Kind: KeyEsc}) {
		t.Errorf("after a lone ESC came %v, want Esc", got)
	}
}

// Keys closed before the terminal has answered DA1 wait for its answer, no
// longer than AskWithin, so it's read rather than echoed once the terminal
// is put back.
func TestClosingKeysWaitsForTheAnswerToDA1(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		answer bool
		least  time.Duration
		most   time.Duration
	}{
		{"answered while closing", true, 0, AskWithin},
		{"never answered", false, AskWithin, AskWithin + 100*time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tty, other := pty(t)
			restore, err := keysMode(tty)
			if err != nil {
				t.Fatal(err)
			}
			k := newKeys(tty, nil, AskBackground, restore)
			k.asked = 1
			k.start()
			if tt.answer {
				time.AfterFunc(20*time.Millisecond, func() { _, _ = other.WriteString("\x1b[?62;22c") }) // the terminal answering
			}
			began := time.Now()
			if err := k.Close(); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took < tt.least || took > tt.most {
				t.Errorf("Close took %s, want between %s and %s", took, tt.least, tt.most)
			}
		})
	}
}

// A hush outside the terminal's foreground sets nothing, as setting it
// would stop the process, and nor does Back until the process is in the
// foreground.
func TestAHushOutsideTheForegroundSetsNothing(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	was, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA)
	if err != nil {
		t.Fatal(err)
	}

	h := Hush(tty)
	back, err := h.Back()

	if back || err != nil {
		t.Errorf("Back() outside the foreground = %t, %v; want nothing set, and no error", back, err)
	}
	if now, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA); err != nil || now.Lflag != was.Lflag {
		t.Errorf("the terminal was set, %v", err)
	}
	if err := h.Close(); err != nil {
		t.Errorf("Close() = %v, want nothing to put back", err)
	}
}
