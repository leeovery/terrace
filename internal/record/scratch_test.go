package record_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/record"
)

// A read's folder is in the state folder, the user's alone, a folder of
// its own for each read; its log is the user's alone and appended to, and
// removing the folder leaves nothing of it.
func TestAScratchIsAPrivateFolderInTheStateFolder(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")

	s, err := record.NewScratch(state)
	if err != nil {
		t.Fatalf("NewScratch() error = %v", err)
	}
	other, err := record.NewScratch(state)
	if err != nil {
		t.Fatalf("NewScratch() error = %v", err)
	}

	if s.Dir() == other.Dir() || filepath.Dir(filepath.Dir(s.Dir())) != state {
		t.Errorf("the reads' folders = %s and %s, want two apart in %s", s.Dir(), other.Dir(), state)
	}
	for _, dir := range []string{state, filepath.Dir(s.Dir()), s.Dir()} {
		wantMode(t, dir, fs.ModeDir|0o700)
	}
	for _, text := range []string{"one\n", "two\n"} {
		f, err := s.LogFile()
		if err != nil {
			t.Fatalf("LogFile() error = %v", err)
		}
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
		_ = f.Close()
	}
	log := filepath.Join(s.Dir(), "log")
	if b, err := os.ReadFile(log); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("the log = %q, %v; want each write appended", b, err)
	}
	wantMode(t, log, 0o600)
	if err := s.Remove(); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if _, err := os.Stat(s.Dir()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the read's folder after Remove(): %v, want it gone", err)
	}
}

func wantMode(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != mode {
		t.Errorf("%s's mode = %v, want %v", path, info.Mode(), mode)
	}
}
