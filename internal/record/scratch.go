package record

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	// readsDir is the folder of the state folder that holds reads' folders.
	readsDir = "reads"
	// readPrefix begins the name of a read's folder, and makingRead the
	// name it has until its lock is held, which a sweep passes over.
	readPrefix = "read-"
	makingRead = "making-"
	// readLockFile is the file in a read's folder whose lock the read
	// holds while it lives.
	readLockFile = leaseFile
)

// Scratch is the folder of a read that keeps no record, as output's: in
// the state folder, the user's alone, and never part of a record. Its
// reader removes it as soon as the read ends; a read whose process died
// first leaves it to the next read's sweep. The read holds a lock in it
// while it lives, which the sweep goes by.
type Scratch struct {
	dir  string
	lock *os.File
}

// NewScratch makes a read's folder in stateDir, the state folder as
// StateDir gives it, checked as Open checks it, once it has removed each
// read's folder whose read is gone. Where the state folder fails, its
// error is a *StateError.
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
	if err := sweepReads(reads); err != nil {
		return nil, fmt.Errorf("sweep the reads gone: %w", err)
	}
	s, err := makeScratch(reads)
	if err != nil {
		return nil, fmt.Errorf("make a read's folder: %w", err)
	}
	return s, nil
}

// makeScratch makes a read's folder in reads, holding its lock: made under
// a name a sweep passes over, it takes the name of a read's once its lock
// is held.
func makeScratch(reads string) (*Scratch, error) {
	making, err := os.MkdirTemp(reads, makingRead)
	if err != nil {
		return nil, err
	}
	s, err := lockScratch(making)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(making))
	}
	dir := filepath.Join(reads, readPrefix+strings.TrimPrefix(filepath.Base(making), makingRead))
	if err := os.Rename(making, dir); err != nil {
		return nil, errors.Join(err, s.lock.Close(), os.RemoveAll(making))
	}
	s.dir = dir
	return s, nil
}

// lockScratch sets dir to the user alone and takes its lock.
func lockScratch(dir string) (*Scratch, error) {
	if err := os.Chmod(dir, dirMode); err != nil {
		return nil, err
	}
	f, err := openFile(filepath.Join(dir, readLockFile), os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	free, err := tryLock(f.Fd(), syscall.LOCK_EX)
	if err == nil && !free {
		err = errors.New("another process holds its lock")
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &Scratch{dir: dir, lock: f}, nil
}

// sweepReads removes each read's folder in reads whose lock no read holds,
// as one whose process died leaves it.
func sweepReads(reads string) error {
	entries, err := os.ReadDir(reads)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), readPrefix) {
			continue
		}
		errs = append(errs, sweepRead(filepath.Join(reads, e.Name())))
	}
	return errors.Join(errs...)
}

// sweepRead removes dir, a read's folder, where its lock is free, taking
// the lock as it does so no new read takes the folder for its own.
func sweepRead(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, readLockFile), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return os.RemoveAll(dir)
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // a lock, nothing written
	free, err := tryLock(f.Fd(), syscall.LOCK_EX)
	if err != nil || !free {
		return err
	}
	return os.RemoveAll(dir)
}

// Dir is the read's folder.
func (s *Scratch) Dir() string { return s.dir }

// LogFile opens the read's raw log to append to, to hand to the tools as
// their output, as a run's LogFile is. Where the state folder fails, its
// error is a *StateError.
func (s *Scratch) LogFile() (*os.File, error) {
	f, err := openFile(s.logPath(), os.O_WRONLY|os.O_APPEND|os.O_CREATE)
	return f, stateFailed(err)
}

// ForgetLog removes the log's name, once the files open on it are all the
// read needs: the tool writing it and the read's reader of it. What's
// written then goes when the last of them closes, whatever ends the read,
// so nothing of it outlives the read, though its process be killed.
func (s *Scratch) ForgetLog() error {
	return stateFailed(os.Remove(s.logPath()))
}

func (s *Scratch) logPath() string { return filepath.Join(s.dir, logFile) }

// Remove removes the read's folder, and all it holds, then gives up its
// lock.
func (s *Scratch) Remove() error {
	return stateFailed(errors.Join(os.RemoveAll(s.dir), s.lock.Close()))
}
