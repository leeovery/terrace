package record_test

import (
	"errors"
	"io"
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

// Once the log's name is forgotten, as the read does once the tool and its
// reader both hold it open, nothing of it is left on disk, though both go
// on writing and reading it.
func TestAScratchsLogOutlivesItsNameWhileItsOpen(t *testing.T) {
	s, err := record.NewScratch(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Remove() }() // a folder of the test's own
	f, err := s.LogFile()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }() // the test's write alone
	r, err := os.Open(filepath.Join(s.Dir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }() // only read

	if err := s.ForgetLog(); err != nil {
		t.Fatalf("ForgetLog() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(s.Dir(), "log")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the log's name after ForgetLog(): %v, want it gone", err)
	}
	if _, err := f.WriteString("hunter2\n"); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(r); err != nil || string(b) != "hunter2\n" {
		t.Errorf("the log read after its name went = %q, %v; want what was written", b, err)
	}
}

// A new read sweeps the folders of reads whose process died, their lock
// free, and leaves a live read's, and one still being made.
func TestANewScratchSweepsTheReadsGone(t *testing.T) {
	state := t.TempDir()
	live, err := record.NewScratch(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = live.Remove() }() // a folder of the test's own
	reads := filepath.Dir(live.Dir())
	gone := filepath.Join(reads, "read-gone")
	making := filepath.Join(reads, "making-now")
	for _, dir := range []string{gone, making} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"live.lock", "log"} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	s, err := record.NewScratch(state)
	if err != nil {
		t.Fatalf("NewScratch() error = %v", err)
	}
	defer func() { _ = s.Remove() }() // a folder of the test's own

	if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the gone read's folder after NewScratch(): %v, want it swept", err)
	}
	for _, dir := range []string{live.Dir(), making, s.Dir()} {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s after NewScratch(): %v, want it kept", dir, err)
		}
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
