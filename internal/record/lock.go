package record

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
)

// lock opens the file at path to read and write, with flag's further modes,
// making it where there's none; then it takes an exclusive lock on it,
// blocking until the lock is free. The lock is the open file's: it goes when
// the file is closed, or its process dies.
func lock(path string, flag int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|flag, fileMode)
	if err != nil {
		return nil, err
	}
	if err := flock(f, syscall.LOCK_EX); err != nil {
		_ = f.Close() // the lock failed; there's nothing to release
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// tryLock takes an exclusive lock on f if it's free, and reports false where
// another open file holds it.
func tryLock(f *os.File) (bool, error) {
	err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return true, nil
}

func flock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// lockRepo takes the repo's lock, under which runs start and offers are
// taken, and is its release.
func (s *Store) lockRepo() (func(), error) {
	f, err := lock(s.path(repoLockFile), 0)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing a lock's file can't lose data
}

// Lease is a run's liveness lock (4.6.6). The run's process holds it for its
// whole life, and the kernel lets it go when the process dies, crash and
// reboot included. A command that finds a live run's lease free closes the
// run as failed.
type Lease struct {
	f *os.File
}

// File is the lease's file, to hand to the run's detached process
// (exec.Cmd.ExtraFiles). The lock is the open file's, so it holds while any
// process the file was handed to keeps it open.
func (l *Lease) File() *os.File { return l.f }

// Close gives the lease up in this process.
func (l *Lease) Close() error { return l.f.Close() }

// AdoptLease takes up the lease handed to this process as fd, and keeps it
// from passing to the processes this one starts, so a tool left running
// can't keep a dead run looking alive. The process keeps the lease for its
// whole life: a lease let go of is collected, and its file closed.
func AdoptLease(fd uintptr) *Lease {
	syscall.CloseOnExec(int(fd))
	return &Lease{f: os.NewFile(fd, leaseFile)}
}

// takeLease takes the run's lease, which no process may hold yet.
func (r *Run) takeLease() (*Lease, error) {
	f, err := os.OpenFile(r.path(leaseFile), os.O_RDWR|os.O_CREATE, fileMode)
	if err != nil {
		return nil, err
	}
	free, err := tryLock(f)
	if err == nil && !free {
		err = fmt.Errorf("take the lease of run %s: another process holds it", r.code)
	}
	if err != nil {
		_ = f.Close() // the lease wasn't taken; there's nothing to release
		return nil, err
	}
	return &Lease{f: f}, nil
}

// alive reports whether the run's process holds its lease.
func (r *Run) alive() (bool, error) {
	f, err := os.Open(r.path(leaseFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }() // releases the lease where this took it
	free, err := tryLock(f)
	return !free, err
}
