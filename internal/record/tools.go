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
// recorded, is alive: its leader's pid names a process that started when
// the leader did, or, where no process has the pid, a process of the group
// outlives its leader, as OpenTofu can outlive Terragrunt. A pid another
// process has is never the group's: macOS gives no process a pid a group
// still has. A run whose tools never started, or have exited, has none.
// Its error is for a record of them that can't be read, or a process that
// can't be asked about.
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
	started, alive, err := processStart(t.Pid)
	if err != nil || alive {
		return alive && started.Equal(t.Started), err
	}
	return groupAlive(t.Pid)
}

// groupAlive reports whether any process is in the process group pgid, as
// kill(-pgid, 0) says. A process it may not signal is one all the same. No
// pgid of 1 or less is a group's: kill reads 0 as the caller's own group,
// and -1 as every process.
func groupAlive(pgid int) (bool, error) {
	if pgid <= 1 {
		return false, nil
	}
	switch err := syscall.Kill(-pgid, 0); {
	case err == nil, errors.Is(err, syscall.EPERM):
		return true, nil
	case errors.Is(err, syscall.ESRCH):
		return false, nil
	default:
		return false, fmt.Errorf("kill -0 of process group %d: %w", pgid, err)
	}
}

// The MIB of sysctl kern.proc.pid, <sys/sysctl.h>'s CTL_KERN, KERN_PROC and
// KERN_PROC_PID: the name syscall.Sysctl reads can't carry the pid.
const (
	ctlKern     = 1
	kernProc    = 14
	kernProcPID = 1
)

// Where the fields read lie in the kernel's struct kinfo_proc on 64-bit
// macOS: its extern_proc's p_starttime, a timeval of 64-bit seconds and
// 32-bit microseconds, then, after two pointers, p_flag and p_stat, its
// p_pid.
const (
	kinfoProcSize  = 648
	startSecondsAt = 0
	startMicrosAt  = 8
	pidAt          = 40
)

// processStart is when the process with pid started, as sysctl
// kern.proc.pid gives it, and false where no process has pid.
func processStart(pid int) (time.Time, bool, error) {
	if pid <= 0 {
		return time.Time{}, false, nil
	}
	mib := [4]int32{ctlKern, kernProc, kernProcPID, int32(pid)}
	var info [kinfoProcSize]byte
	n := uintptr(len(info))
	_, _, errno := syscall.Syscall6(syscall.SYS___SYSCTL,
		uintptr(unsafe.Pointer(&mib[0])), uintptr(len(mib)),
		uintptr(unsafe.Pointer(&info[0])), uintptr(unsafe.Pointer(&n)), 0, 0)
	switch {
	case errno != 0:
		return time.Time{}, false, fmt.Errorf("sysctl kern.proc.pid.%d: %w", pid, errno)
	case n == 0:
		return time.Time{}, false, nil
	case n < pidAt+4 || int32(binary.NativeEndian.Uint32(info[pidAt:])) != int32(pid):
		return time.Time{}, false, fmt.Errorf("sysctl kern.proc.pid.%d: a process of another shape", pid)
	}
	seconds := int64(binary.NativeEndian.Uint64(info[startSecondsAt:]))
	micros := int64(int32(binary.NativeEndian.Uint32(info[startMicrosAt:])))
	return time.Unix(seconds, micros*int64(time.Microsecond)).UTC(), true, nil
}
