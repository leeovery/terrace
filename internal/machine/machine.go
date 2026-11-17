// Package machine reads which Mac this process runs on, and which boot of
// it: what a run's record notes of where its process runs. main reads it
// once and passes it in.
package machine

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"github.com/leeovery/terrace/internal/seam"
)

// ErrNoBoot is returned, wrapped, where the system names no boot.
var ErrNoBoot = errors.New("the system names no boot")

// This is the Mac this process runs on: its name and hardware id, each empty
// where the system won't say, and its boot, which it must.
func This() (seam.Host, error) {
	boot, err := syscall.Sysctl("kern.bootsessionuuid")
	if err != nil {
		return seam.Host{}, fmt.Errorf("read this machine's boot: sysctl kern.bootsessionuuid: %w", err)
	}
	if boot == "" {
		return seam.Host{}, fmt.Errorf("read this machine's boot: %w", ErrNoBoot)
	}
	name, err := os.Hostname()
	if err != nil {
		name = ""
	}
	return seam.Host{Name: name, Machine: hostUUID(), Boot: boot}, nil
}

// hostUUID is the hardware's id, as gethostuuid gives it, empty where it
// can't be read within a second. kern.uuid, which looks like it, is the
// kernel's build.
func hostUUID() string {
	var id [16]byte
	// A wait of zero is a wait without end.
	wait := syscall.Timespec{Sec: 1}
	_, _, errno := syscall.Syscall(syscall.SYS_GETHOSTUUID, uintptr(unsafe.Pointer(&id[0])), uintptr(unsafe.Pointer(&wait)), 0)
	if errno != 0 || id == [16]byte{} {
		return ""
	}
	return fmt.Sprintf("%X-%X-%X-%X-%X", id[0:4], id[4:6], id[6:8], id[8:10], id[10:16])
}
