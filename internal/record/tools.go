package record

import (
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// tools is the process group a run's tools run in, by its leader: its pid,
// and when it started, so a pid the system has given another process since
// is never taken for it.
type tools struct {
	Pid     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// ToolsStarted records the process group the run's tools run in, by its
// leader's pid, in the run's folder, readable by the user alone. The run's
// process calls it as soon as it starts them. Terragrunt runs in a session
// of its own and outlives the run's process, so while the group is alive a
// run whose process has gone is taken as live, holding its units, and it's
// closed as failed only once the group has gone (4.6.6). Nothing ever
// signals the group: stopping OpenTofu mid-apply can leave a lock held and
// a resource half made. A leader already gone records nothing. Where the
// state folder fails, its error is a *StateError.
func (r *Run) ToolsStarted(pid int) error {
	started, alive, err := processStart(pid)
	if err != nil || !alive {
		return err
	}
	b, err := json.Marshal(tools{Pid: pid, Started: started})
	if err == nil {
		err = writeFile(r.path(toolsFile), b)
	}
	if err != nil {
		return stateFailed(fmt.Errorf("record the tools of run %s: %w", r.code, err))
	}
	return nil
}

// ToolsExited clears what ToolsStarted recorded, once the tools have
// exited. Where the state folder fails, its error is a *StateError.
func (r *Run) ToolsExited() error {
	if err := os.Remove(r.path(toolsFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return stateFailed(fmt.Errorf("clear the tools of run %s: %w", r.code, err))
	}
	return nil
}

// toolsAlive reports whether the process group the run's tools run in, as
// recorded, is alive: recorded since the machine last booted, its leader's
// pid names a process that started when the leader did, or, where no
// process has the pid, the group is still the tools', as groupAlive says,
// as OpenTofu can outlive Terragrunt. A pid another process has is never
// the group's: macOS gives no process a pid a group still has. A run whose
// tools never started, or have exited, has none. Its error is for a record
// of them that can't be read, or a process that can't be asked about.
func (r *Run) toolsAlive() (bool, error) {
	b, err := os.ReadFile(r.path(toolsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var t tools
	if err := json.Unmarshal(b, &t); err != nil {
		return false, fmt.Errorf("read %s: %w", r.path(toolsFile), err)
	}
	booted, err := bootTime()
	if err != nil || booted.After(t.Started) {
		return false, err
	}
	started, alive, err := processStart(t.Pid)
	if err != nil || alive {
		return alive && started.Equal(t.Started), err
	}
	return groupAlive(t.Pid, os.Getuid())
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
// carry the pid or the group, and kern.boottime, a timeval it cuts short.
const (
	ctlKern      = 1
	kernProc     = 14
	kernProcPID  = 1
	kernProcPgrp = 2
	kernBoottime = 21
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
	timevalSize   = 16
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
// to join between its two reads; a group growing past it is the error.
func groupMembers(pgid int) ([]member, error) {
	mib := []int32{ctlKern, kernProc, kernProcPgrp, int32(pgid)}
	size, err := sysctl(mib, nil)
	if err != nil {
		return nil, fmt.Errorf("sysctl kern.proc.pgrp.%d: %w", pgid, err)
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

// bootTime is when the machine last booted, as sysctl kern.boottime gives
// it.
func bootTime() (time.Time, error) {
	var tv [timevalSize]byte
	n, err := sysctl([]int32{ctlKern, kernBoottime}, tv[:])
	switch {
	case err != nil:
		return time.Time{}, fmt.Errorf("sysctl kern.boottime: %w", err)
	case n != timevalSize:
		return time.Time{}, fmt.Errorf("sysctl kern.boottime: %d bytes, want %d", n, timevalSize)
	}
	return timeval(tv[:]), nil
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
