package record

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"syscall"
)

// lock opens the file at path to read and write, with flag's further modes,
// then takes an exclusive lock on it, waiting until the lock is free. The
// lock is the open file's: it goes when the file is closed, or its process
// dies.
//
// The wait has no way out but bounded: the repo's lock is held only while a
// run starts or an offer is taken, and a run's while one event is checked
// and written, never while a tool runs.
func lock(path string, flag int) (*os.File, error) {
	f, err := openFile(path, os.O_RDWR|flag)
	if err != nil {
		return nil, err
	}
	if err := flock(f.Fd(), syscall.LOCK_EX); err != nil {
		_ = f.Close() // the lock failed; there's nothing to release
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// tryLock takes the lock how asks for on fd if it's free, and reports false
// where another open file holds one in its way.
func tryLock(fd uintptr, how int) (bool, error) {
	err := flock(fd, how|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func flock(fd uintptr, how int) error {
	for {
		err := syscall.Flock(int(fd), how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// lockRepo takes the repo's lock, under which runs start and offers are
// taken, and is its release.
func (s *Store) lockRepo() (func(), error) {
	f, err := lock(s.path(repoLockFile), os.O_CREATE)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing a lock's file can't lose data
}

// Lease is a run's liveness lock (4.6.6), as Start gives it: the run's
// process holds it for its whole life, and the kernel lets it go when the
// process dies, crash and reboot included. A command on the run's host that
// finds a live run's lease free closes the run as failed.
type Lease struct {
	f *os.File
}

// File is the lease's file, to hand to the run's detached process
// (exec.Cmd.ExtraFiles), which takes it up with Store.Adopt. The lock is the
// open file's, so it holds while any process the file was handed to keeps
// it open.
func (l *Lease) File() *os.File { return l.f }

// Close gives the lease up in this process.
func (l *Lease) Close() error {
	owned.drop(l.f.Name())
	return l.f.Close()
}

// owned are the paths of the leases this process holds. A process never
// probes a lease of its own: where flock is emulated with fcntl's locks, as
// on NFS, closing the probe's file would drop the process's lock with it.
var owned = leases{paths: map[string]int{}}

type leases struct {
	mu    sync.Mutex
	paths map[string]int
}

func (l *leases) add(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.paths[path]++
}

func (l *leases) drop(path string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.paths[path]--; l.paths[path] <= 0 {
		delete(l.paths, path)
	}
}

func (l *leases) holds(path string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.paths[path] > 0
}

// takeLease takes the run's lease, which no process may hold yet.
func (r *Run) takeLease() (*Lease, error) {
	f, err := openFile(r.path(leaseFile), os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	free, err := tryLock(f.Fd(), syscall.LOCK_EX)
	if err == nil && !free {
		err = errors.New("another process holds it")
	}
	if err != nil {
		_ = f.Close() // the lease wasn't taken; there's nothing to release
		return nil, fmt.Errorf("take the lease of run %s: %w", r.code, err)
	}
	owned.add(f.Name())
	return &Lease{f: f}, nil
}

// Adopt is the run with code, its lease handed to this process as fd by the
// process that started it, which this process takes up and keeps for its
// whole life. The lease isn't passed to the processes this one starts, so a
// tool left running can't keep a dead run looking alive. fd is kept as it
// is, never wrapped in a file whose collection would close it.
func (s *Store) Adopt(code string, fd uintptr) (*Run, error) {
	r, err := s.Run(code)
	if err != nil {
		return nil, err
	}
	if err := sameFile(fd, r.path(leaseFile)); err != nil {
		return nil, fmt.Errorf("adopt the lease of run %s: %w", code, err)
	}
	syscall.CloseOnExec(int(fd))
	owned.add(r.path(leaseFile))
	return r, nil
}

// sameFile refuses an fd that isn't open on the file at path.
func sameFile(fd uintptr, path string) error {
	var open, named syscall.Stat_t
	if err := syscall.Fstat(int(fd), &open); err != nil {
		return err
	}
	if err := syscall.Stat(path, &named); err != nil {
		return err
	}
	if open.Dev != named.Dev || open.Ino != named.Ino {
		return fmt.Errorf("fd %d isn't open on %s", fd, path)
	}
	return nil
}

// leaseHeld reports whether a process holds the run's lease. It asks for a
// shared lock, so probes never collide with each other, and on a file open
// to read alone, which NFS allows a shared lock on.
func (r *Run) leaseHeld() (bool, error) {
	f, err := os.Open(r.path(leaseFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }() // releases the probe's lock where it took one
	free, err := tryLock(f.Fd(), syscall.LOCK_SH)
	if err != nil {
		return false, fmt.Errorf("probe the lease of run %s: %w", r.code, err)
	}
	return !free, nil
}

// gone reports whether the live run in st has lost its process. Only its
// own host can tell: a run on another host reads as alive. One whose host
// has booted since it started is gone, whatever its lease says; one in this
// process is alive, its lease never probed.
func (r *Run) gone(st RunState) (bool, error) {
	here := r.store.host
	switch {
	case st.Host.Name != here.Name:
		return false, nil
	case st.Host.Boot != "" && here.Boot != "" && st.Host.Boot != here.Boot:
		return true, nil
	case owned.holds(r.path(leaseFile)):
		return false, nil
	}
	held, err := r.leaseHeld()
	return !held, err
}
