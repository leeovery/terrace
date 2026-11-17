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

// A code is a letter, a digit, a letter and a digit, in lower case, none of
// them one read as another (4.1.3).
func TestParseCodeTakesOnlyTheCodesForm(t *testing.T) {
	tests := []struct {
		code string
		want bool
	}{
		{"k7f2", true},
		{"z9a2", true},
		{"l7f2", false},
		{"k1f2", false},
		{"k7o2", false},
		{"k7f0", false},
		{"i7f2", false},
		{"K7F2", false},
		{"k7f", false},
		{"k7f2a", false},
		{"7kf2", false},
		{"../a", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			code, err := seam.ParseCode(tt.code)
			if tt.want && (err != nil || code != seam.Code(tt.code)) {
				t.Errorf("ParseCode(%q) = %q, %v, want it", tt.code, code, err)
			}
			if !tt.want && !errors.Is(err, seam.ErrUnknownValue) {
				t.Errorf("ParseCode(%q) error = %v, want ErrUnknownValue", tt.code, err)
			}
		})
	}
}

// A start's code of another form is refused as it's read, as it is as it's
// written.
func TestAStartsCodeIsReadOnlyInACodesForm(t *testing.T) {
	b, err := seam.MarshalEntry(seam.Entry{Time: planned, Event: seam.RunStarted{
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
