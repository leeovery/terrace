package record_test

import (
	"os"
	"path/filepath"
	"testing"
)

// Decision 76: what home's last discovery found is kept in the repo's
// folder, the user's alone, each keep replacing the last whole; where
// nothing is kept, it's nothing; and no run takes it for one of its own.
func TestWhatHomeFoundIsKeptWholeAndNoRunReadsIt(t *testing.T) {
	dir := t.TempDir()
	s := openStoreIn(t, dir, newClock())
	if got, err := s.Found(); err != nil || got != nil {
		t.Fatalf("Found() before any is kept = %q, %v; want nothing", got, err)
	}

	for _, kept := range []string{"a longer first discovery", "then"} {
		if err := s.KeepFound([]byte(kept)); err != nil {
			t.Fatalf("KeepFound() error = %v", err)
		}
		if got, err := openStoreIn(t, dir, newClock()).Found(); err != nil || string(got) != kept {
			t.Errorf("Found() = %q, %v; want %q", got, err, kept)
		}
	}

	files, err := filepath.Glob(filepath.Join(dir, "*", "found*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("the kept files = %v, %v; want one", files, err)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the kept file's mode = %v, %v; want the user's alone", info.Mode(), err)
	}
	if runs, err := s.List(t.Context()); err != nil || len(runs) != 0 {
		t.Errorf("List() = %+v, %v; want no run", runs, err)
	}
}
