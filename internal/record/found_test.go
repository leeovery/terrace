package record_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Decision 76: what home's last discovery in a checkout found is kept in
// the repo's folder, the user's alone, each keep replacing the last whole,
// and each checkout's apart, as a worktree on another branch has other
// units; where nothing is kept, it's nothing; and no run takes it for one
// of its own.
func TestWhatHomeFoundIsKeptWholeForEachCheckout(t *testing.T) {
	dir := t.TempDir()
	s := openStoreIn(t, dir, newClock())
	main, worktree := t.TempDir(), t.TempDir()
	if got, err := s.Found(main); err != nil || got != nil {
		t.Fatalf("Found() before any is kept = %q, %v; want nothing", got, err)
	}

	for _, kept := range []string{`{"units":["a longer first discovery"]}`, `{"units":[]}`} {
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
	if strings.Contains(filepath.Base(files[0]), filepath.Base(main)) {
		t.Errorf("the kept file %s names the checkout, want it named by a hash of it", files[0])
	}
	if runs, err := s.List(t.Context()); err != nil || len(runs) != 0 {
		t.Errorf("List() = %+v, %v; want no run", runs, err)
	}
}

// A keep clears what's left over: a write a process left unfinished over a
// minute ago, never one still under way; and what was kept of a checkout
// that's gone, as a removed worktree.
func TestKeepingWhatHomeFoundClearsWhatsLeftOver(t *testing.T) {
	dir := t.TempDir()
	clk := newClock()
	s := openStoreIn(t, dir, clk)
	main, removed := t.TempDir(), filepath.Join(t.TempDir(), "worktree")
	if err := os.Mkdir(removed, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{main, removed} {
		if err := s.KeepFound(root, []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "found-*"))
	if err != nil || len(files) != 2 {
		t.Fatalf("the kept files = %v, %v; want two", files, err)
	}
	repo := filepath.Dir(files[0])
	old, fresh := filepath.Join(repo, ".found-left-1"), filepath.Join(repo, ".found-writing-2")
	for _, f := range []string{old, fresh} {
		if err := os.WriteFile(f, []byte("part"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(old, clk.Now().Add(-2*time.Minute), clk.Now().Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(fresh, clk.Now(), clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}

	if err := s.KeepFound(main, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("a write left unfinished two minutes ago is still there (%v), want it cleared", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a write under way was cleared (%v), want it left", err)
	}
	if got, err := s.Found(removed); err != nil || got != nil {
		t.Errorf("Found() of a removed checkout = %q, %v; want it cleared", got, err)
	}
	if got, err := s.Found(main); err != nil || string(got) != `{}` {
		t.Errorf("Found() = %q, %v; want what was kept", got, err)
	}
}

// Two homes in one checkout keeping at once: neither keep fails, and a
// reader never sees part of one.
func TestTwoHomesKeepingAtOnceKeepEachWhole(t *testing.T) {
	dir := t.TempDir()
	a, b := openStoreIn(t, dir, newClock()), openStoreIn(t, dir, newClock())
	root := t.TempDir()
	wa, wb := `"`+strings.Repeat("a", 64<<10)+`"`, `"`+strings.Repeat("b", 64<<10)+`"`
	var failed, torn atomic.Int64
	var writers, reader sync.WaitGroup
	stop := make(chan struct{})
	for _, w := range []struct {
		keep func(string, []byte) error
		data string
	}{{a.KeepFound, wa}, {b.KeepFound, wb}} {
		writers.Go(func() {
			for range 100 {
				if err := w.keep(root, []byte(w.data)); err != nil {
					failed.Add(1)
				}
			}
		})
	}
	reader.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if got, err := a.Found(root); err == nil && got != nil && string(got) != wa && string(got) != wb {
				torn.Add(1)
			}
		}
	})
	writers.Wait()
	close(stop)
	reader.Wait()
	if failed.Load() > 0 || torn.Load() > 0 {
		t.Errorf("%d keeps of 200 failed and %d reads saw part of one; want none", failed.Load(), torn.Load())
	}
}
