package runner

import (
	"errors"
	"fmt"
	"syscall"
)

// ErrNoSuchProcess is returned, wrapped, for a pid no process of a run's
// can have: none above 1, which is launchd's, and where 0 and below would
// signal a group, or every process.
var ErrNoSuchProcess = errors.New("no process a run's can have")

// Interrupt sends the process pid one interrupt, as a cancel of a run whose
// own process has gone sends its Terragrunt (decision 52): the process
// alone, never its group, so OpenTofu hears it only as Terragrunt passes
// it on. A process already gone is no error: nothing's left to interrupt.
func Interrupt(pid int) error {
	if pid <= 1 {
		return fmt.Errorf("interrupt process %d: %w", pid, ErrNoSuchProcess)
	}
	err := syscall.Kill(pid, syscall.SIGINT)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("interrupt process %d: %w", pid, err)
	}
	return nil
}
