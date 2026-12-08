package home

import "testing"

// A waiting run's words give way before its flags: whole where they fit,
// else cut at a clause, else at a word, marked " …"; mid-word only where
// not even the first word fits.
func TestAStatesWordsAreCutWhole(t *testing.T) {
	t.Parallel()
	const words = "waits for your approval, then your delete sign-in"
	tests := []struct {
		name string
		room int
		want string
	}{
		{"they fit", 49, words},
		{"the first clause fits", 48, "waits for your approval …"},
		{"the first clause just fits", 25, "waits for your approval …"},
		{"only words fit", 24, "waits for your …"},
		{"not even a word fits", 4, "wai…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := cutWhole(words, tt.room); got != tt.want {
				t.Errorf("cutWhole(%q, %d) = %q, want %q", words, tt.room, got, tt.want)
			}
		})
	}
}
