package terminal_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// Ctrl-C arrives as a key, as the view sets the terminal, and so do the
// arrows, in either cursor mode, and Backspace; any other escape sequence, as a modified
// arrow sends or a late answer to the background query, is dropped whole, however the reads split it, so none of its bytes is
// taken for a key; a control character inside one ends it and is read as
// its key; ESC ESC is Esc, then a sequence; a pause ends a lone ESC as Esc,
// and drops ESC and an introducer alone, a typed Alt-key, while a sequence
// left unfinished waits for its end, a second's quiet at most; one longer
// than any a terminal sends is dropped to its end; and a bracketed paste is
// dropped whole.
func TestADecoderReadsTheKeysAViewTakes(t *testing.T) {
	t.Parallel()
	ctrlC, esc, enter := terminal.Key{Kind: terminal.KeyCtrlC}, terminal.Key{Kind: terminal.KeyEsc}, terminal.Key{Kind: terminal.KeyEnter}
	r := func(c rune) terminal.Key { return terminal.Key{Rune: c} }
	up, down := terminal.Key{Kind: terminal.KeyUp}, terminal.Key{Kind: terminal.KeyDown}
	left, right := terminal.Key{Kind: terminal.KeyLeft}, terminal.Key{Kind: terminal.KeyRight}
	quiet := func(pauses int, before, after string) []string {
		return slices.Concat([]string{before}, slices.Repeat([]string{pause}, pauses), []string{after})
	}
	tests := []struct {
		name  string
		reads []string
		want  []terminal.Key
	}{
		{"Ctrl-C", []string{"\x03"}, []terminal.Key{ctrlC}},
		{"Esc with nothing after it", []string{"\x1b", pause}, []terminal.Key{esc}},
		{"Esc not yet followed", []string{"\x1b"}, nil},
		{"Enter", []string{"\r"}, []terminal.Key{enter}},
		{"Backspace, as DEL and as BS", []string{"\x7f", "\x08"}, []terminal.Key{{Kind: terminal.KeyBackspace}, {Kind: terminal.KeyBackspace}}},
		{"characters", []string{"dé"}, []terminal.Key{r('d'), r('é')}},
		{"a character split across reads", []string{"\xc3", "\xa9"}, []terminal.Key{r('é')}},
		{"the arrows", []string{"\x1b[A", "\x1b[B", "\x1b[D", "\x1b[C"}, []terminal.Key{up, down, left, right}},
		{"the arrows in the application cursor mode", []string{"\x1bOA", "\x1bOB", "\x1bOD", "\x1bOC"}, []terminal.Key{up, down, left, right}},
		{"an arrow and a key", []string{"\x1b[Ad"}, []terminal.Key{up, r('d')}},
		{"an arrow split after its ESC", []string{"\x1b", "[A", pause}, []terminal.Key{up}},
		{"a modified arrow dropped", []string{"\x1b[1;5Ad"}, []terminal.Key{r('d')}},
		{"another CSI dropped", []string{"\x1b[5~d"}, []terminal.Key{r('d')}},
		{"a late answer to OSC 11 dropped", []string{"\x1b]11;rgb:2e2e/3434/4040\x07c"}, []terminal.Key{r('c')}},
		{"a late answer to OSC 11 split before its d", []string{"\x1b]11;rgb:", "dddd/cccc/cccc\x07"}, nil},
		{"a late answer to DA1 dropped", []string{"\x1b[?62;22c"}, nil},
		{"a late answer to DA1 split before its c", []string{"\x1b[?62;22", "c", pause}, nil},
		{"other controls dropped", []string{"\x01\x02d"}, []terminal.Key{r('d')}},
		{"Esc, then DA1's answer", []string{"\x1b\x1b[?62;22c"}, []terminal.Key{esc}},
		{"Ctrl-C inside a CSI", []string{"\x1b[1\x03d"}, []terminal.Key{ctrlC, r('d')}},
		{"Ctrl-C after Esc", []string{"\x1b\x03"}, []terminal.Key{esc, ctrlC}},
		{"Ctrl-C after Esc and O", []string{"\x1bO\x03"}, []terminal.Key{ctrlC}},
		{"an OSC left unfinished, cut short after a pause by Ctrl-C", []string{"\x1b]1", pause, "\x03", pause, "d"}, []terminal.Key{ctrlC, r('d')}},
		{"a CSI left unfinished kept across a pause, to its final byte", []string{"\x1b[1", pause, ";2", pause, "Ad"}, []terminal.Key{r('d')}},
		{"an OSC's answer kept across a pause, to its ST", []string{"\x1b]11;", pause, "rgb:1a1a/1b1b/2626\x1b\\d"}, []terminal.Key{r('d')}},
		{"a CSI longer than any a terminal sends, dropped to its end", []string{"\x1b[" + strings.Repeat("1;", 200), strings.Repeat("2;", 100) + "Ad"}, []terminal.Key{r('d')}},
		{"a string longer than any, dropped to its ST across reads", []string{"\x1b]" + strings.Repeat("x", 300) + "\x1b", "\\d"}, []terminal.Key{r('d')}},
		{"a string longer than any, cut short by Ctrl-C", []string{"\x1b]" + strings.Repeat("x", 300), "\x03d"}, []terminal.Key{ctrlC, r('d')}},
		{"a bracketed paste dropped whole", []string{"\x1b[200~cat notes.txt\ra\x1b[201~d"}, []terminal.Key{r('d')}},
		{"a bracketed paste over reads, its end split", []string{"\x1b[200~ab", pause, "c\x03\x1b[2", "01~d"}, []terminal.Key{r('d')}},
		{"a bracketed paste holding an ESC, through a pause", []string{"\x1b[200~a\x1b", pause, "[201~d"}, []terminal.Key{r('d')}},
		{"Esc then P, a string cut short by Ctrl-C", []string{"\x1b", "P", "\x03d"}, []terminal.Key{ctrlC, r('d')}},
		{"a string ended by ST", []string{"\x1bP1$r\x1b\\d"}, []terminal.Key{r('d')}},
		{"a string cut short by ESC", []string{"\x1b]11;\x1b[Ad"}, []terminal.Key{up, r('d')}},
		{"Alt-[ dropped at a pause", []string{"\x1b[", pause, "a"}, []terminal.Key{r('a')}},
		{"Alt-O dropped at a pause", []string{"\x1bO", pause, "a"}, []terminal.Key{r('a')}},
		{"a paste left unfinished, dropped after a second's quiet", quiet(10, "\x1b[200~ab", "d"), []terminal.Key{r('d')}},
		{"a paste left unfinished, kept over less", quiet(9, "\x1b[200~ab", "d\x1b[201~"), nil},
		{"a CSI left unfinished, dropped after a second's quiet", quiet(10, "\x1b[1", "d"), []terminal.Key{r('d')}},
		{"a CSI left unfinished, kept over less", quiet(9, "\x1b[1", "d"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := decoded(tt.reads)
			for i := range got {
				got[i].Burst = false
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("reads %q gave %v, want %v", tt.reads, got, tt.want)
			}
		})
	}
}

// pause stands, among a test's reads, for one that got nothing.
const pause = ""

// decoded is the keys a decoder gives for reads.
func decoded(reads []string) []terminal.Key {
	var d terminal.Decoder
	var got []terminal.Key
	for _, read := range reads {
		if read == pause {
			got = append(got, d.Idle()...)
			continue
		}
		got = append(got, d.Feed([]byte(read))...)
	}
	return got
}

// A key is a burst where its read held more than the key's own bytes, or
// a sequence or paste ran into or out of its read; a key read alone, Esc
// typed alone among them, isn't (decision 38).
func TestADecoderMarksTheKeysOfABurst(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		reads []string
		want  []bool
	}{
		{"a key alone", []string{"a"}, []bool{false}},
		{"a character of two bytes alone", []string{"é"}, []bool{false}},
		{"Ctrl-C alone", []string{"\x03"}, []bool{false}},
		{"Esc typed alone", []string{"\x1b", pause}, []bool{false}},
		{"an arrow alone", []string{"\x1b[A"}, []bool{false}},
		{"a key alone after a sequence's read", []string{"\x1b[1;5A", "a"}, []bool{false}},
		{"two keys in a read", []string{"ab"}, []bool{true, true}},
		{"a key after an arrow", []string{"\x1b[Aa"}, []bool{true, true}},
		{"a key after another sequence", []string{"\x1b[5~a"}, []bool{true}},
		{"a key after a paste holding its own end", []string{"\x1b[200~see the plan\x1b[201~a\x1b[201~"}, []bool{true}},
		{"a key before a sequence ran out of its read", []string{"a\x1b["}, []bool{true}},
		{"a key after a sequence ran into its read", []string{"\x1b[1", "~a"}, []bool{true}},
		{"a key after a paste ended in its read", []string{"\x1b[200~x", "\x1b[201~a"}, []bool{true}},
		{"Esc read after a key", []string{"a\x1b", pause}, []bool{true, true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []bool
			for _, k := range decoded(tt.reads) {
				got = append(got, k.Burst)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("reads %q gave bursts %v, want %v", tt.reads, got, tt.want)
			}
		})
	}
}

// The background is read from the OSC 11 answer wherever it sits among the
// terminal's answers, ended by BEL or ST (design/terminal-ui.md, "Dark or
// light").
func TestParseAnswerFindsTheBackground(t *testing.T) {
	t.Parallel()
	dark := ink.RGB{R: 0x2e, G: 0x34, B: 0x40}
	tests := []struct {
		name   string
		answer string
		want   ink.RGB
		ok     bool
	}{
		{"ended by BEL", "\x1b]11;rgb:2e2e/3434/4040\x07", dark, true},
		{"ended by ST", "\x1b]11;rgb:2e2e/3434/4040\x1b\\", dark, true},
		{"before DA1's answer", "\x1b]11;rgb:2e2e/3434/4040\x07\x1b[?62;22c", dark, true},
		{"after a key typed", "d\x1b]11;rgb:2e2e/3434/4040\x07", dark, true},
		{"DA1's answer alone", "\x1b[?62;22c", ink.RGB{}, false},
		{"cut short", "\x1b]11;rgb:2e2e/34", ink.RGB{}, false},
		{"nothing", "", ink.RGB{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := terminal.ParseAnswer([]byte(tt.answer))
			if got != tt.want || ok != tt.ok {
				t.Errorf("ParseAnswer(%q) = %v, %t; want %v, %t", tt.answer, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// A file that's no terminal is never asked anything: it has no size, no
// background, and takes no keys.
func TestAFileThatsNoTerminalIsAskedNothing(t *testing.T) {
	t.Parallel()
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }() // a temporary file, only read here

	if terminal.IsTerminal(f) {
		t.Error("IsTerminal(a file) = true, want false")
	}
	if cols, rows := terminal.Size(f); cols != 0 || rows != 0 {
		t.Errorf("Size(a file) = %d, %d; want none", cols, rows)
	}
	if _, err := terminal.OpenKeys(f, f, terminal.AskBackground); !errors.Is(err, terminal.ErrNotTerminal) {
		t.Errorf("OpenKeys(a file) = %v, want %v, and no background asked", err, terminal.ErrNotTerminal)
	}
	if info, err := f.Stat(); err != nil || info.Size() != 0 {
		t.Errorf("the file holds %d bytes (%v), want none written to it", info.Size(), err)
	}
}
