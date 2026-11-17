package repo

import "testing"

// A capital and its decomposed spelling fold alike, as do case and form.
func TestFoldTakesEverySpellingAlike(t *testing.T) {
	tests := []struct{ name, a, b string }{
		{"I with a dot above", "İstanbul", "İstanbul"},
		{"an accent", "café", "café"},
		{"case and form at once", "CAFÉ", "café"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if fold(tt.a) != fold(tt.b) {
				t.Errorf("fold(%q) = %q, fold(%q) = %q, want them alike", tt.a, fold(tt.a), tt.b, fold(tt.b))
			}
		})
	}
}
