package seam_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

var codeForm = regexp.MustCompile(`^[a-hjkmnp-z][2-9][a-hjkmnp-z][2-9]$`)

// RandomCode draws every code's form, and every character each place may
// hold.
func TestRandomCodesAreLetterDigitLetterDigitWithoutLookalikes(t *testing.T) {
	seen := make([]map[byte]bool, 4)
	for i := range seen {
		seen[i] = map[byte]bool{}
	}
	for range 20000 {
		code, err := seam.RandomCode()
		if err != nil {
			t.Fatalf("RandomCode() error = %v", err)
		}
		if !codeForm.MatchString(string(code)) {
			t.Fatalf("RandomCode() = %q, want letter, digit, letter, digit without l, o, i, 0 or 1", code)
		}
		for i := range code {
			seen[i][code[i]] = true
		}
	}
	for i, want := range []int{23, 8, 23, 8} {
		if len(seen[i]) != want {
			t.Errorf("RandomCode() drew %d characters at %d in 20000 codes, want all %d", len(seen[i]), i, want)
		}
	}
}

// A code is a letter, a digit, a letter and a digit, in lower case (4.1.3).
func TestParseCodeTakesACodesForm(t *testing.T) {
	for _, s := range []string{"k7f2", "z9a2", "a2b3"} {
		t.Run(s, func(t *testing.T) {
			if code, err := seam.ParseCode(s); err != nil || code != seam.Code(s) {
				t.Errorf("ParseCode(%q) = %q, %v, want it", s, code, err)
			}
		})
	}
}

// A code holds no character read as another, l, o, i, 0 or 1, nor any other
// form (4.1.3).
func TestParseCodeRefusesAnyOtherForm(t *testing.T) {
	for _, s := range []string{"l7f2", "k1f2", "k7o2", "k7f0", "i7f2", "K7F2", "k7f", "k7f2a", "7kf2", "../a", ""} {
		t.Run(s, func(t *testing.T) {
			if _, err := seam.ParseCode(s); !errors.Is(err, seam.ErrUnknownValue) {
				t.Errorf("ParseCode(%q) error = %v, want ErrUnknownValue", s, err)
			}
		})
	}
}

// A start's code of another form is refused as it's read, as it is as it's
// written.
func TestAStartsCodeIsReadOnlyInACodesForm(t *testing.T) {
	b, _, err := seam.EncodeEntry(seam.Entry{Time: planned, Event: seam.RunStarted{
		Code: "k7f2", Verb: config.VerbApply, Target: path("acme-prod"), By: seam.ByYou,
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
	}})
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Replace(string(b), `"code":"k7f2"`, `"code":"k1f2"`, 1)
	if line == string(b) {
		t.Fatalf("the start's line %s names no code k7f2", b)
	}

	if _, err := seam.UnmarshalEntry([]byte(line)); !errors.Is(err, seam.ErrUnknownValue) {
		t.Errorf("UnmarshalEntry(%s) error = %v, want the code refused with ErrUnknownValue", line, err)
	}
}
