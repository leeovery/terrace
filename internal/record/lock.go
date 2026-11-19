package record

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

const (
	// firstWait and longestWait bound the backoff between tries for a lock
	// another process holds.
	firstWait   = time.Millisecond
	longestWait = 25 * time.Millisecond
)

// lock opens the file at path to read and write, with flag's further modes,
// then takes an exclusive lock on it, trying again until the lock is free or
// ctx ends. The lock is the open file's: it goes when the file is closed, or
// its process dies.
func lock(ctx context.Context, path string, flag int) (*os.File, error) {
	f, err := openFile(path, os.O_RDWR|flag)
	if err != nil {
		return nil, err
	}
	if err := waitLock(ctx, f.Fd()); err != nil {
		_ = f.Close() // the lock wasn't taken; there's nothing to release
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return f, nil
}

// waitLock takes an exclusive lock on fd, polling with a backoff, as a
// flock that blocks can't be given up when ctx ends.
func waitLock(ctx context.Context, fd uintptr) error {
	wait := firstWait
	for {
		free, err := tryLock(fd, syscall.LOCK_EX)
		if err != nil || free {
			return err
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		wait = min(2*wait, longestWait)
	}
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
func (s *Store) lockRepo(ctx context.Context) (func(), error) {
	f, err := lock(ctx, s.path(repoLockFile), os.O_CREATE)
	if err != nil {
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing a lock's file can't lose data
}

// Lease is a run's liveness lock (4.6.6), as Start gives it: the run's
// process holds it for its whole life, and the kernel lets it go when the
// process dies, crash and reboot included. A command that finds the lease
// of a run with no close free closes the run: as failed where it was live,
// and else as it ended.
type Lease struct {
	f    *os.File
	info fs.FileInfo
}

// File is the lease's file, to hand to the run's detached process
// (exec.Cmd.ExtraFiles), which takes it up with Store.Adopt. The lock is the
// open file's, so it holds while any process the file was handed to keeps
// it open.
func (l *Lease) File() *os.File { return l.f }

// Close gives the lease up in this process.
func (l *Lease) Close() error {
	owned.drop(l.info)
	return stateFailed(l.f.Close())
}

// owned are the leases this process holds, by the files they lock. It
// guards a process-wide resource, the process's own locks. It's a
// backstop: on a local disk, a probe from this process finds its own lease
// held as any other's, but a run's process knows its lease is held, so it
// never probes it, and needn't be able to.
var owned = &leases{}

type leases struct {
	mu   sync.Mutex
	held []fs.FileInfo
}

func (l *leases) add(info fs.FileInfo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held = append(l.held, info)
}

func (l *leases) drop(info fs.FileInfo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.IndexFunc(l.held, func(h fs.FileInfo) bool { return os.SameFile(h, info) }); i >= 0 {
		l.held = slices.Delete(l.held, i, i+1)
	}
}

func (l *leases) holds(info fs.FileInfo) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.held, func(h fs.FileInfo) bool { return os.SameFile(h, info) })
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
	var info fs.FileInfo
	if err == nil {
		info, err = f.Stat()
	}
	if err != nil {
		_ = f.Close() // the lease wasn't taken; there's nothing to release
		return nil, fmt.Errorf("take the lease of run %s: %w", r.code, err)
	}
	owned.add(info)
	return &Lease{f: f, info: info}, nil
}

// Adopt is the run with code, its lease handed to this process as fd by the
// process that started it, which this process takes up and keeps for its
// whole life. fd must be open on the run's lease and hold its lock. The
// lease isn't passed to the processes this one starts, so a tool left
// running can't keep a dead run looking alive. fd is kept as it is, never
// wrapped in a file whose collection would close it.
func (s *Store) Adopt(code seam.Code, fd uintptr) (*Run, error) {
	r, err := s.Run(code)
	if err != nil {
		return nil, err
	}
	info, err := r.adopt(fd)
	if err != nil {
		return nil, stateFailed(fmt.Errorf("adopt the lease of run %s: %w", code, err))
	}
	syscall.CloseOnExec(int(fd))
	owned.add(info)
	return r, nil
}

// adopt checks fd is open on the run's lease and holds its lock, and is the
// lease's file's info. A lock taken on fd succeeds where fd holds it and
// where it's free alike, so the lease must be found held first: then the
// lock taken on fd succeeds only where fd is what holds it.
func (r *Run) adopt(fd uintptr) (fs.FileInfo, error) {
	path := r.path(leaseFile)
	var open, named syscall.Stat_t
	if err := syscall.Fstat(int(fd), &open); err != nil {
		return nil, fmt.Errorf("fstat fd %d: %w", fd, err)
	}
	if err := syscall.Stat(path, &named); err != nil {
		return nil, fmt.Errorf("stat %s: %w", path, err)
	}
	if open.Dev != named.Dev || open.Ino != named.Ino {
		return nil, fmt.Errorf("fd %d isn't open on %s", fd, path)
	}
	held, err := r.leaseHeld()
	if err != nil {
		return nil, err
	}
	if !held {
		return nil, fmt.Errorf("fd %d doesn't hold the lease: no process does", fd)
	}
	ours, err := tryLock(fd, syscall.LOCK_EX)
	if err != nil {
		return nil, fmt.Errorf("lock fd %d: %w", fd, err)
	}
	if !ours {
		return nil, fmt.Errorf("fd %d doesn't hold the lease: another process does", fd)
	}
	return os.Stat(path)
}

// leaseHeld reports whether a process holds the run's lease. It asks for a
// shared lock, so probes never collide with each other, on a file open to
// read alone.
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

// gone reports whether the run in st has lost its process, and the tools it
// started. A run from another boot has: a process doesn't outlive its
// kernel. One from this boot is judged by its lease, never probed where
// this process holds it, then, its lease free, by its tools' process group,
// which outlives the run's process: a run whose group is alive hasn't gone
// (4.6.6). A run whose boot can't be read is judged as one from this boot.
// A run whose lease or tools can't be probed hasn't, as far as anyone can
// tell.
func (r *Run) gone(st RunState) (bool, error) {
	if st.Host.Boot != "" && st.Host.Boot != r.store.host.Boot {
		return true, nil
	}
	info, err := os.Stat(r.path(leaseFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case owned.holds(info):
		return false, nil
	default:
		if held, err := r.leaseHeld(); held || err != nil {
			return false, err
		}
	}
	alive, err := r.toolsAlive()
	return !alive && err == nil, err
}
