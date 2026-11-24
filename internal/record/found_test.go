package record_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Decision 76: what home's last discovery in a checkout found is kept in
// the repo's folder, the user's alone, each keep replacing the last whole,
// and each checkout's apart, as a worktree on another branch has other
// units; where nothing is kept, it's nothing; a write a process left
// unfinished is cleared by the next; and no run takes it for one of its
// own.
func TestWhatHomeFoundIsKeptWholeForEachCheckout(t *testing.T) {
	dir := t.TempDir()
	s := openStoreIn(t, dir, newClock())
	const main, worktree = "/src/infra", "/src/infra-feature"
	if got, err := s.Found(main); err != nil || got != nil {
		t.Fatalf("Found() before any is kept = %q, %v; want nothing", got, err)
	}

	for _, kept := range []string{"a longer first discovery", "then"} {
		if err := s.KeepFound(main, []byte(kept)); err != nil {
			t.Fatalf("KeepFound() error = %v", err)
		}
		if got, err := openStoreIn(t, dir, newClock()).Found(main); err != nil || string(got) != kept {
			t.Errorf("Found() = %q, %v; want %q", got, err, kept)
		}
	}
	if got, err := s.Found(worktree); err != nil || got != nil {
		t.Errorf("Found() in another checkout = %q, %v; want nothing", got, err)
	}

	files, err := filepath.Glob(filepath.Join(dir, "*", "found-*"))
	if err != nil || len(files) != 1 {
		t.Fatalf("the kept files = %v, %v; want one", files, err)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the kept file's mode = %v, %v; want the user's alone", info.Mode(), err)
	}
	stale := filepath.Join(filepath.Dir(files[0]), "."+filepath.Base(files[0])+"-123")
	if err := os.WriteFile(stale, []byte("part"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.KeepFound(main, []byte("again")); err != nil {
		t.Fatalf("KeepFound() error = %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("a write left unfinished is still there (%v), want it cleared", err)
	}
	if runs, err := s.List(t.Context()); err != nil || len(runs) != 0 {
		t.Errorf("List() = %+v, %v; want no run", runs, err)
	}
	if strings.Contains(filepath.Base(files[0]), "infra") {
		t.Errorf("the kept file %s names the checkout, want it named by a hash of it", files[0])
	}
}
