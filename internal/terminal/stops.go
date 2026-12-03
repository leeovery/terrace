package terminal

import (
	"errors"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// ErrHungUp is returned where the terminal is gone once the process is
// continued: it hung up while the process was stopped.
var ErrHungUp = errors.New("the terminal hung up")

// stops is Ctrl-Z as the process takes it. Once a view takes it, the
// process keeps it for the rest of its life, as a notified signal can't be
// handed back to the system: with no view up, Ctrl-Z stops the process as
// the system would.
var stops struct {
	once sync.Once
	mu   sync.Mutex
	// owned is whether the process takes Ctrl-Z; it doesn't where it
	// started with SIGTSTP ignored.
	owned bool
	// view is where the view up is told of Ctrl-Z, nil where none is.
	view chan os.Signal
}

// own takes SIGTSTP for the rest of the process's life, where it didn't
// start ignored, handing each to the view up, or stopping the process
// where none is.
func own() {
	if signal.Ignored(syscall.SIGTSTP) {
		return
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGTSTP)
	stops.owned = true
	go func() {
		for sig := range c {
			stops.mu.Lock()
			view := stops.view
			stops.mu.Unlock()
			if view == nil {
				_ = stopProcess() // nothing to tell where it can't stop
				continue
			}
			select {
			case view <- sig:
			default: // a Ctrl-Z already waits on the view
			}
		}
	}()
}

// stopProcess stops the process until it's continued, as Ctrl-Z would. It's
// SIGSTOP, which can't be caught, rather than SIGTSTP, which the process
// takes itself. A process in an orphaned group isn't stopped: nothing could
// continue it, so the system drops a Ctrl-Z there, and so does this.
func stopProcess() error {
	if orphaned() {
		return nil
	}
	return unix.Kill(unix.Getpid(), unix.SIGSTOP)
}

// orphaned reports whether the process's group is orphaned, as the system
// counts it: no process outside it in its session can continue it, as
// where terrace is a pane's or an ssh session's first process. Where the
// system won't say, it isn't.
func orphaned() bool {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", unix.Getpid())
	return err == nil && kp.Eproc.Jobc == 0
}

// Stops is Ctrl-Z as a view answers it, on the terminal term, until it's
// released.
type Stops struct {
	c    chan os.Signal
	term *os.File
}

// TakeStops makes Ctrl-Z the view's to answer until Release, before the
// view sets the terminal, so no Ctrl-Z falls between; nil where the
// process started with SIGTSTP ignored, which leaves it so.
func TakeStops(term *os.File) *Stops {
	stops.once.Do(own)
	if !stops.owned {
		return nil
	}
	s := &Stops{c: make(chan os.Signal, 1), term: term}
	stops.mu.Lock()
	stops.view = s.c
	stops.mu.Unlock()
	return s
}

// C is the person's Ctrl-Z, each to be answered with Suspend.
func (s *Stops) C() <-chan os.Signal { return s.c }

// Pauser is the terminal's mode a view sets, put back around a stop, and
// set again once the process is back in the foreground (Back).
type Pauser interface {
	Pause() error
	Resume() error
	Back() (bool, error)
}

// Suspend answers a Ctrl-Z: keys, nil where none are read, put back, the
// process stopped as Ctrl-Z would stop it, and once continued the keys
// set again. A Ctrl-Z typed again before the stop is dropped, so the
// process isn't stopped again as soon as it's continued. It's ErrHungUp
// where the terminal is gone by then. In an orphaned group, the Ctrl-Z is
// dropped, as the system would drop it, and the view goes on.
func (s *Stops) Suspend(keys Pauser) error {
	if orphaned() {
		return nil
	}
	if keys != nil {
		if err := keys.Pause(); err != nil {
			return err
		}
	}
	if err := stopProcess(); err != nil {
		return err
	}
	select {
	case <-s.c:
	default:
	}
	if !IsTerminal(s.term) {
		return ErrHungUp
	}
	if keys != nil {
		return keys.Resume()
	}
	return nil
}

// Release hands Ctrl-Z back: with no view up, it stops the process.
func (s *Stops) Release() {
	stops.mu.Lock()
	defer stops.mu.Unlock()
	if stops.view == s.c {
		stops.view = nil
	}
}
