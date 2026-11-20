package frametest

import (
	"os"
	"path/filepath"
	"testing"
)

// CheckText holds text to the golden file at path, byte for byte, as plain
// output and the texts outside the terminal are held. Run with -update, it
// writes text there instead.
func CheckText(t *testing.T, path, text string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v: write it with -update", err)
	}
	if text != string(want) {
		t.Errorf("drawn otherwise than %s:\n%s\nwant\n%s", path, text, want)
	}
}
