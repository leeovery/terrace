package record

import (
	"regexp"
	"testing"
)

var codeForm = regexp.MustCompile(`^[a-hjkmnp-z][2-9][a-hjkmnp-z][2-9]$`)

func TestRandomCodesAreLetterDigitLetterDigitWithoutLookalikes(t *testing.T) {
	seen := make([]map[byte]bool, 4)
	for i := range seen {
		seen[i] = map[byte]bool{}
	}
	for range 20000 {
		code, err := randomCode()
		if err != nil {
			t.Fatalf("randomCode() error = %v", err)
		}
		if !codeForm.MatchString(code) {
			t.Fatalf("randomCode() = %q, want letter, digit, letter, digit without l, o, i, 0 or 1", code)
		}
		for i := range code {
			seen[i][code[i]] = true
		}
	}
	for i, chars := range seen {
		if want := len(codeSet(i)); len(chars) != want {
			t.Errorf("randomCode() drew %d characters at %d in 20000 codes, want all %d", len(chars), i, want)
		}
	}
}

// A code is a letter, a digit, a letter and a digit, in lower case, none of
// them one read as another (4.1.3).
func TestValidCodeTakesOnlyTheCodesForm(t *testing.T) {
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
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			if got := validCode(tt.code); got != tt.want {
				t.Errorf("validCode(%q) = %v, want %v", tt.code, got, tt.want)
			}
		})
	}
}
