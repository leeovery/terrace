package record

import (
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"
	"unsafe"

	"github.com/leeovery/terrace/internal/errkind"
)

// tools is the process group a run's tools run in, by its leader: its pid,
// and when it started, so a pid the system has given another process since
// is never taken for it; and the boot session it ran in, as the record's
// host gives it, as no process outlives its kernel.
type tools struct {
	Pid     int       `json:"pid"`
	Started time.Time `json:"started"`
	Boot    string    `json:"boot,omitempty"`
}

// ToolsStarted records the process group the run's tools run in, by its
// leader's pid, and the boot session they run in, in the run's folder,
// readable by the user alone. The run's process calls it as soon as it
// starts them. Terragrunt runs in a session of its own and outlives the
// run's process, so while the group is alive a run whose process has gone
// is taken as live, holding its units, and it's closed only once the group
// has gone (4.6.6). Nothing ever signals the group, and its leader is sent
// its interrupt once at most, as ToolsInterrupted and InterruptOrphaned
// record it: stopping OpenTofu mid-apply can leave a lock held and a
// resource half made. A leader already gone records nothing. Where the
// state folder fails, its error is a *StateError.
func (r *Run) ToolsStarted(pid int) error {
	started, alive, err := processStart(pid)
	if err != nil || !alive {
		return err
	}
	if err := r.writeTools(tools{Pid: pid, Started: started, Boot: r.store.host.Boot}); err != nil {
		return stateFailed(fmt.Errorf("record the tools of run %s: %w", r.code, err))
	}
	return nil
}

// ToolsInterrupted records that the leader of the run's tools is sent its
// interrupt, as the run's process sends it when its context ends, just
// before it's sent: so nothing sends it a second, as InterruptOrphaned
// would once the run's process has gone, since OpenTofu takes a second as
// a call to stop at once (decision 52). It's recorded apart from the
// tools, whose start the runner may interrupt before ToolsStarted records
// it, until ToolsExited clears both. Its error is a *StateError where it
// knows no kind of its own.
//
// It takes no lock, so a busy record never holds the interrupt up: only
// the run's process calls it, which holds the lease, and InterruptOrphaned
// sends nothing while the lease is held, so the two never race.
func (r *Run) ToolsInterrupted() error {
	if _, err := r.markInterrupted(); err != nil {
		return interruptFailed(fmt.Errorf("record the interrupt of run %s's tools: %w", r.code, err))
	}
	return nil
}

// markInterrupted makes the record of the interrupt of the run's tools,
// and reports whether it made it: false where it was made already. Making
// it is the check and the set in one step. It's never synced, so it never
// holds an interrupt up: a crash that loses what the disk hadn't yet
// written ends Terragrunt with it.
func (r *Run) markInterrupted() (bool, error) {
	path := r.path(interruptedFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileMode)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, errors.Join(err, removeIfThere(path))
	}
	return true, nil
}

// InterruptOrphaned sends the leader of the run's tools, Terragrunt, its
// interrupt through send, where the run's process has gone and they run on
// (decision 58), not yet sent it: nothing else would send it, and a cancel
// is Terragrunt's own interrupt (decision 52). Under the run's lock, it
// records the interrupt, then sends it, so it's sent once at most, whoever
// sends it; where send fails, it clears the record again, for a later try
// to send it. It reports whether it sent it. Its error, a *StateError
// where it knows no kind of its own, is for a lease, a record of the tools
// or a process that can't be read or asked about, or send's.
func (r *Run) InterruptOrphaned(ctx context.Context, send func(pid int) error) (bool, error) {
	sent, err := r.interruptOrphaned(ctx, send)
	if err != nil {
		return false, interruptFailed(fmt.Errorf("interrupt run %s's tools: %w", r.code, err))
	}
	return sent, nil
}

// interruptOrphaned is InterruptOrphaned, but for its error's words and
// kind. It probes the lease before it takes the run's lock, as a cancel
// tries it every second while the run's process lives, then again under
// the lock.
func (r *Run) interruptOrphaned(ctx context.Context, send func(pid int) error) (bool, error) {
	if held, err := r.leaseHeld(); held || err != nil {
		return false, err
	}
	var sent bool
	_, err := r.locked(ctx, func(*tx) error {
		t, ok, err := r.orphaned()
		if !ok || err != nil {
			return err
		}
		made, err := r.markInterrupted()
		if !made || err != nil {
			return err
		}
		if err := send(t.Pid); err != nil {
			return errors.Join(err, removeIfThere(r.path(interruptedFile)))
		}
		sent = true
		return nil
	})
	return sent, err
}

// interruptFailed is err, a failure to interrupt a run's tools or record
// it, as a *StateError where it knows no kind of its own: what failed is
// terrace's own state folder, or a call to the system.
func interruptFailed(err error) error {
	if _, kinded := errkind.Of(err); kinded {
		return err
	}
	return &StateError{Err: err}
}

// writeTools writes t as the run's tools, readable by the user alone.
func (r *Run) writeTools(t tools) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	return writeFile(r.path(toolsFile), b)
}

// ToolsExited clears what ToolsStarted and ToolsInterrupted recorded, once
// the tools have exited: the tools first, so a run's process that dies
// between leaves no tools for an interrupt to go to. Where the state
// folder fails, its error is a *StateError.
func (r *Run) ToolsExited() error {
	if err := errors.Join(removeIfThere(r.path(toolsFile)), removeIfThere(r.path(interruptedFile))); err != nil {
		return stateFailed(fmt.Errorf("clear the tools of run %s: %w", r.code, err))
	}
	return nil
}

// ToolsStarting clears the interrupt recorded for the run's last tools, as
// the run's process is about to start its next: left where ToolsExited
// failed to clear it, it would stand for the next, and keep a cancel from
// ever sending them theirs. Where it fails, the next tools mustn't start.
// Where the state folder fails, its error is a *StateError.
func (r *Run) ToolsStarting() error {
	if err := removeIfThere(r.path(interruptedFile)); err != nil {
		return stateFailed(fmt.Errorf("clear the last interrupt of run %s's tools: %w", r.code, err))
	}
	return nil
}

// removeIfThere removes the file at path, which needn't be there.
func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// toolsAlive reports whether the process group the run's tools run in, as
// recorded, is alive: its leader's pid names a process that started when
// the leader did, or, where no process has the pid, the group, recorded in
// this boot session, is still the tools', as groupAlive says, as OpenTofu
// can outlive Terragrunt. A pid another process has is never the group's:
// macOS gives no process a pid a group still has. A group whose boot
// session wasn't recorded is judged as one of this boot, as gone judges a
// run. A run whose tools never started, or have exited, has none. Its
// error is for a record of them that can't be read, or a process that
// can't be asked about.
func (r *Run) toolsAlive() (bool, error) {
	t, ok, err := r.tools()
	if !ok || err != nil {
		return false, err
	}
	started, alive, err := processStart(t.Pid)
	switch {
	case err != nil || alive:
		return alive && started.Equal(t.Started), err
	case t.Boot != "" && t.Boot != r.store.host.Boot:
		return false, nil
	}
	return groupAlive(t.Pid, os.Getuid())
}

// tools are the run's tools as recorded, and false where none are: they
// never started, or have exited.
func (r *Run) tools() (tools, bool, error) {
	b, err := os.ReadFile(r.path(toolsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return tools{}, false, nil
	}
	if err != nil {
		return tools{}, false, err
	}
	var t tools
	if err := json.Unmarshal(b, &t); err != nil {
		return tools{}, false, fmt.Errorf("read %s: %w", r.path(toolsFile), err)
	}
	return t, true, nil
}

// orphaned is the run's tools as recorded, where the run's process has gone
// and their leader runs on: false where the run's process holds its lease,
// or the leader isn't alive. The leader is the one recorded only while its
// pid is still the
// process that started when it did, so a pid the system has given another
// process since is never taken for it. Its error is for a lease or a
// record of the tools that can't be read, or a process that can't be
// asked about.
func (r *Run) orphaned() (tools, bool, error) {
	held, err := r.leaseHeld()
	if held || err != nil {
		return tools{}, false, err
	}
	t, recorded, err := r.tools()
	if !recorded || err != nil {
		return tools{}, false, err
	}
	started, alive, err := processStart(t.Pid)
	if !alive || err != nil || !started.Equal(t.Started) {
		return tools{}, false, err
	}
	return t, true, nil
}

// groupAlive reports whether the process group pgid is still a run's tools,
// for the user uid: Terragrunt leads a session of its own, so its group is
// that session, and a process of it is uid's and in the session pgid. A
// group whose pgid a process in another session has taken since, as a
// shell's pipeline does, isn't. No pgid of 1 or less is the tools': 1 is
// launchd's.
func groupAlive(pgid, uid int) (bool, error) {
	if pgid <= 1 {
		return false, nil
	}
	members, err := groupMembers(pgid)
	if err != nil {
		return false, err
	}
	for _, m := range members {
		if m.uid != uid {
			continue
		}
		switch sid, err := syscall.Getsid(m.pid); {
		case errors.Is(err, syscall.ESRCH):
		case err != nil:
			return false, fmt.Errorf("getsid of process %d: %w", m.pid, err)
		case sid == pgid:
			return true, nil
		}
	}
	return false, nil
}

// member is a process of a group: its pid, and its real user's id.
type member struct {
	pid, uid int
}

// The MIBs of the sysctls read, <sys/sysctl.h>'s CTL_KERN and the rest:
// kern.proc.pid and kern.proc.pgrp, whose names syscall.Sysctl reads can't
// carry the pid or the group.
const (
	ctlKern      = 1
	kernProc     = 14
	kernProcPID  = 1
	kernProcPgrp = 2
)

// Where the fields read lie in the kernel's struct kinfo_proc on 64-bit
// macOS: its extern_proc's p_starttime, a timeval, then, after two
// pointers, p_flag and p_stat, its p_pid; and past the extern_proc, its
// eproc's e_pcred's p_ruid, after the eproc's two pointers, the pcred's
// lock and its pointer.
const (
	kinfoProcSize = 648
	startAt       = 0
	pidAt         = 40
	ruidAt        = 392
)

// processStart is when the process with pid started, as sysctl
// kern.proc.pid gives it, and false where no process has pid.
func processStart(pid int) (time.Time, bool, error) {
	if pid <= 0 {
		return time.Time{}, false, nil
	}
	var info [kinfoProcSize]byte
	n, err := sysctl([]int32{ctlKern, kernProc, kernProcPID, int32(pid)}, info[:])
	switch {
	case err != nil:
		return time.Time{}, false, fmt.Errorf("sysctl kern.proc.pid.%d: %w", pid, err)
	case n == 0:
		return time.Time{}, false, nil
	case n < pidAt+4 || int32(binary.NativeEndian.Uint32(info[pidAt:])) != int32(pid):
		return time.Time{}, false, fmt.Errorf("sysctl kern.proc.pid.%d: a process of another shape", pid)
	}
	return timeval(info[startAt:]), true, nil
}

// groupMembers are the processes of the process group pgid, as sysctl
// kern.proc.pgrp gives them. The size the kernel gives has room for a few
// to join between its two reads; a group growing past it is the error. A
// group the size says has no process has none: a read into no room would
// read the size again.
func groupMembers(pgid int) ([]member, error) {
	mib := []int32{ctlKern, kernProc, kernProcPgrp, int32(pgid)}
	size, err := sysctl(mib, nil)
	switch {
	case err != nil:
		return nil, fmt.Errorf("sysctl kern.proc.pgrp.%d: %w", pgid, err)
	case size == 0:
		return nil, nil
	}
	info := make([]byte, size)
	n, err := sysctl(mib, info)
	switch {
	case err != nil:
		return nil, fmt.Errorf("sysctl kern.proc.pgrp.%d: %w", pgid, err)
	case n%kinfoProcSize != 0:
		return nil, fmt.Errorf("sysctl kern.proc.pgrp.%d: processes of another shape", pgid)
	}
	var members []member
	for p := info[:n]; len(p) > 0; p = p[kinfoProcSize:] {
		members = append(members, member{
			pid: int(int32(binary.NativeEndian.Uint32(p[pidAt:]))),
			uid: int(binary.NativeEndian.Uint32(p[ruidAt:])),
		})
	}
	return members, nil
}

// timeval reads b's struct timeval of 64-bit seconds and 32-bit
// microseconds, in UTC.
func timeval(b []byte) time.Time {
	seconds := int64(binary.NativeEndian.Uint64(b))
	micros := int64(int32(binary.NativeEndian.Uint32(b[8:])))
	return time.Unix(seconds, micros*int64(time.Microsecond)).UTC()
}

// sysctl reads the sysctl mib names into out, and is how many bytes it
// gave; with out empty, how many it would give.
func sysctl(mib []int32, out []byte) (int, error) {
	n := uintptr(len(out))
	var p unsafe.Pointer
	if len(out) > 0 {
		p = unsafe.Pointer(&out[0])
	}
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(p), uintptr(unsafe.Pointer(&n)), 0, 0)
	if errno != 0 {
		return 0, errno
	}
	return int(n), nil
}
