package record

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// readsDir is the folder of the state folder that holds reads' folders.
const readsDir = "reads"

// Scratch is the folder of a read that keeps no record, as output's: in
// the state folder, the user's alone, and never part of a record. Its
// reader removes it as soon as the read ends.
type Scratch struct {
	dir string
}

// NewScratch makes a read's folder in stateDir, the state folder as
// StateDir gives it, checked as Open checks it. Where the state folder
// fails, its error is a *StateError.
func NewScratch(stateDir string) (*Scratch, error) {
	s, err := newScratch(stateDir)
	return s, stateFailed(err)
}

func newScratch(stateDir string) (*Scratch, error) {
	reads := filepath.Join(stateDir, readsDir)
	if err := checkFolder(stateDir, fileSystemOf); err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", err)
	}
	if err := ensureDir(reads); err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", err)
	}
	if err := checkFolder(reads, fileSystemOf); err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", err)
	}
	dir, err := os.MkdirTemp(reads, "read-")
	if err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", err)
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", errors.Join(err, os.Remove(dir)))
	}
	return &Scratch{dir: dir}, nil
}

// Dir is the read's folder.
func (s *Scratch) Dir() string { return s.dir }

// LogFile opens the read's raw log to append to, to hand to the tools as
// their output, as a run's LogFile is. Where the state folder fails, its
// error is a *StateError.
func (s *Scratch) LogFile() (*os.File, error) {
	f, err := openFile(filepath.Join(s.dir, logFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	return f, stateFailed(err)
}

// Remove removes the read's folder, and all it holds.
func (s *Scratch) Remove() error {
	return stateFailed(os.RemoveAll(s.dir))
}
