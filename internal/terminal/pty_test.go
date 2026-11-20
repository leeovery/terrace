package terminal

import (
	"fmt"
	"os"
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
// none can end the view or write over it; and it's put back as it was.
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
	if set.Lflag&(unix.ICANON|unix.ECHO|unix.IEXTEN) != 0 {
		t.Errorf("lflag = %#x, want ICANON, ECHO and IEXTEN cleared", set.Lflag)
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
	if back.Lflag != was.Lflag || back.Cc != was.Cc {
		t.Error("the terminal wasn't put back as it was")
	}
}

// The background is asked with the terminal already set, and read until
// the terminal answers DA1, every byte after it kept as keys typed: a late
// answer never reaches the person's shell.
func TestTheBackgroundIsReadToDA1AndWhatFollowsKept(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restore() }() // the test's own pty
	if _, err := other.WriteString("\x1b]11;rgb:f6f6/f2f2/eeee\x07\x1b[?62;22cd"); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	bg, ok, early := askBackground(int(tty.Fd()), tty)
	if took := time.Since(began); took >= AskWithin {
		t.Errorf("asking took %s, want it done as DA1 answered, well within %s", took, AskWithin)
	}
	if want := (ink.RGB{R: 0xf6, G: 0xf2, B: 0xee}); !ok || bg != want {
		t.Errorf("askBackground() = %v, %t; want %v", bg, ok, want)
	}
	if string(early) != "d" {
		t.Errorf("kept %q after DA1, want the key typed, d", early)
	}
}

// A terminal that answers nothing is waited on no longer than AskWithin.
func TestATerminalThatAnswersNothingIsWaitedOnNoLonger(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = restore() }() // the test's own pty
	began := time.Now()
	got := readAnswers(int(tty.Fd()), began.Add(AskWithin))
	if took := time.Since(began); took > AskWithin+50*time.Millisecond || len(got) > 0 {
		t.Errorf("read %q over %s, want nothing within %s", got, took, AskWithin)
	}
}

// The reader takes keys as they're typed: what came in while the
// background was asked first, a late answer split across reads dropped
// whole, and a lone Esc a key once nothing follows it.
func TestTheReaderTakesKeysAsTheyreTyped(t *testing.T) {
	t.Parallel()
	tty, other := pty(t)
	restore, err := keysMode(tty)
	if err != nil {
		t.Fatal(err)
	}
	k := &Keys{in: tty, c: make(chan Key), restore: restore, early: []byte("a")}
	k.start()
	defer func() { _ = k.Close() }() // the test's own pty
	next := func() Key {
		t.Helper()
		select {
		case key := <-k.C():
			return key
		case <-time.After(2 * time.Second):
			t.Fatal("no key came")
			return Key{}
		}
	}
	if got := next(); got != (Key{Rune: 'a'}) {
		t.Errorf("first came %v, want a, typed while the background was asked", got)
	}
	for _, write := range []string{"\x1b[?62;2", "2cd"} {
		if _, err := other.WriteString(write); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := next(); got != (Key{Rune: 'd'}) {
		t.Errorf("after a split answer to DA1 came %v, want d alone", got)
	}
	if _, err := other.WriteString("\x1b"); err != nil {
		t.Fatal(err)
	}
	if got := next(); got != (Key{Kind: KeyEsc}) {
		t.Errorf("after a lone ESC came %v, want Esc", got)
	}
}
