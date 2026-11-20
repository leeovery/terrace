package runner

import (
	"context"
	"errors"
	"slices"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// fakeProcess records the signals it's sent, and refuses them once gone.
// Signal 0 asks whether it's there, as kill(2) takes it, and isn't
// recorded.
type fakeProcess struct {
	mu   sync.Mutex
	got  []syscall.Signal
	gone bool
	// endsOn is the signal it ends on, where there's one.
	endsOn syscall.Signal
	// vanishesAt, where it's set, is the ask from which signal 0 finds it
	// gone, its id since taken by another: a signal sent anyway lands on
	// that other, and is recorded.
	vanishesAt int
	asked      int
}

func (p *fakeProcess) Signal(sig syscall.Signal) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return syscall.ESRCH
	}
	if sig == 0 {
		p.asked++
		if p.vanishesAt > 0 && p.asked >= p.vanishesAt {
			return syscall.ESRCH
		}
		return nil
	}
	p.got = append(p.got, sig)
	p.gone = sig == syscall.SIGKILL || sig == p.endsOn
	return nil
}

func (p *fakeProcess) signals() []syscall.Signal {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

// run is a streamed run's leader and its group, as stop sees them, and
// its onInterrupt.
type run struct {
	leader, group *fakeProcess
	hook          *interruptHook
}

func newRun() run { return run{leader: &fakeProcess{}, group: &fakeProcess{}, hook: &interruptHook{}} }

// interruptHook is a run's onInterrupt: it records, each time it's
// called, the signals its leader had been sent by then.
type interruptHook struct {
	mu     sync.Mutex
	before [][]syscall.Signal
}

func (h *interruptHook) call(leader *fakeProcess) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before = append(h.before, leader.signals())
}

func (h *interruptHook) calls() [][]syscall.Signal {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.before)
}

// stopping runs stop on r in the bubble, and gives what it returns once
// done closes.
func (r run) stopping(ctx context.Context, done <-chan struct{}) <-chan []syscall.Signal {
	sent := make(chan []syscall.Signal)
	go func() { sent <- stop(ctx, heralded{r.leader, func() { r.hook.call(r.leader) }}, r.group, done, Grace) }()
	return sent
}

func TestStopSendsNothingToARunThatEndsByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		done := make(chan struct{})
		sent := r.stopping(t.Context(), done)

		close(done)

		if got := <-sent; got != nil || r.leader.signals() != nil || r.group.signals() != nil || r.hook.calls() != nil {
			t.Errorf("stop sent %v, the leader %v, the group %v, calling onInterrupt %v, to a run that ended by itself; want nothing",
				got, r.leader.signals(), r.group.signals(), r.hook.calls())
		}
	})
}

// Decision 52: a heralded leader's onInterrupt is called once, before its
// interrupt is sent, so what it records is on record before the leader
// hears it.
func TestStopHeraldsTheInterruptBeforeItsSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Wait()
		close(done)
		<-sent

		if calls := r.hook.calls(); len(calls) != 1 || calls[0] != nil {
			t.Errorf("onInterrupt was called with the leader sent %v, want once, before any signal", calls)
		}
	})
}

// The leader alone is interrupted: it passes the interrupt on to its
// children, and one of the run's own as well would reach them twice.
func TestStopInterruptsTheLeaderAloneAsItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Sleep(Grace - time.Nanosecond)
		leader, group := r.leader.signals(), r.group.signals()
		close(done)

		want := []syscall.Signal{syscall.SIGINT}
		if !slices.Equal(leader, want) || group != nil {
			t.Errorf("within the grace, the leader was sent %v and the group %v, want %v to the leader alone", leader, group, want)
		}
		if returned := <-sent; !slices.Equal(returned, want) {
			t.Errorf("stop returned %v, want %v", returned, want)
		}
	})
}

// What a run's leader left of its group once it exited is ended: at once
// on a cancelled run, which has had its grace, else with a terminate, and
// a kill only where something's still there once the grace is over. Each
// signal goes only to a group just found there: one gone since the last
// look, its id perhaps another's now, is sent nothing.
func TestEndLeftEndsWhatTheLeaderLeftOfItsGroup(t *testing.T) {
	tests := []struct {
		name  string
		group *fakeProcess
		grace time.Duration
		want  []syscall.Signal
		// waits reports whether the grace is waited out.
		waits bool
	}{
		{"sends nothing where nothing's left", &fakeProcess{gone: true}, Grace, nil, false},
		{"terminates what's left", &fakeProcess{endsOn: syscall.SIGTERM}, Grace, []syscall.Signal{syscall.SIGTERM}, false},
		{"kills what's left once the grace is over", &fakeProcess{}, Grace, []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL}, true},
		{"kills what's left at once with no grace", &fakeProcess{endsOn: syscall.SIGTERM}, 0, []syscall.Signal{syscall.SIGKILL}, false},
		{"sends nothing to a group gone since its first look", &fakeProcess{vanishesAt: 2}, 0, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started := time.Now()

				got := endLeft(tt.group, tt.grace)

				if !slices.Equal(got, tt.want) || !slices.Equal(tt.group.signals(), tt.want) {
					t.Errorf("endLeft() = %v, sent %v, want %v", got, tt.group.signals(), tt.want)
				}
				if took := time.Since(started); (took >= Grace) != tt.waits {
					t.Errorf("endLeft() took %v, want the grace waited out %v", took, tt.waits)
				}
			})
		})
	}
}

func TestStopKillsTheGroupOnceTheGraceIsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Sleep(Grace)
		synctest.Wait()
		group := r.group.signals()
		close(done)

		if want := []syscall.Signal{syscall.SIGKILL}; !slices.Equal(group, want) {
			t.Errorf("the group was sent %v once the grace was over, want %v", group, want)
		}
		if got, want := <-sent, []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}; !slices.Equal(got, want) {
			t.Errorf("stop returned %v once the grace was over, want %v", got, want)
		}
	})
}

// Once the leader is reaped, its id is free for another process to lead
// a group by, so the grace's kill goes to no group.
func TestStopKillsNoGroupOnceTheLeaderIsReaped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run{leader: &fakeProcess{endsOn: syscall.SIGINT}, group: &fakeProcess{}, hook: &interruptHook{}}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Sleep(Grace)
		synctest.Wait()
		close(done)

		if got, want := <-sent, []syscall.Signal{syscall.SIGINT}; !slices.Equal(got, want) || r.group.signals() != nil {
			t.Errorf("stop returned %v and sent the group %v once the leader was reaped, want %v and nothing to the group", got, r.group.signals(), want)
		}
	})
}

// A run that ended as its context did, before the interrupt reached it,
// was sent nothing, so it can still read as the success it was.
func TestStopCountsNoSignalAGoneLeaderRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run{leader: &fakeProcess{gone: true}, group: &fakeProcess{gone: true}, hook: &interruptHook{}}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Wait()
		close(done)

		if got := <-sent; len(got) != 0 {
			t.Errorf("stop reported %v sent to a run that was gone, want none", got)
		}
	})
}

func TestEndingIsSignalledOnlyWhereASignalWasSent(t *testing.T) {
	tests := []struct {
		name   string
		ending Ending
		want   bool
	}{
		{"none sent", Ending{}, false},
		{"an interrupt", Ending{Signals: []syscall.Signal{syscall.SIGINT}}, true},
		{"an interrupt and a kill", Ending{Signals: []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}}, true},
		{"none sent, though what it left was ended", Ending{Left: []syscall.Signal{syscall.SIGINT}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ending.Signalled(); got != tt.want {
				t.Errorf("%v.Signalled() = %v, want %v", tt.ending, got, tt.want)
			}
		})
	}
}

func TestEndingIsKilledOnlyWhereTheRunWasKilled(t *testing.T) {
	tests := []struct {
		name   string
		ending Ending
		want   bool
	}{
		{"none sent", Ending{}, false},
		{"an interrupt", Ending{Signals: []syscall.Signal{syscall.SIGINT}}, false},
		{"an interrupt and a kill", Ending{Signals: []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}}, true},
		{"what it left killed", Ending{Left: []syscall.Signal{syscall.SIGKILL}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ending.Killed(); got != tt.want {
				t.Errorf("%v.Killed() = %v, want %v", tt.ending, got, tt.want)
			}
		})
	}
}

// A run whose context has already ended never starts: its error says
// so, holding the context's. The binary's one that isn't there, so a run
// that did start would fail for that instead.
func TestARunOfAnEndedContextNeverStarts(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cmd := Command{Name: "terrace-no-such-binary"}
	log := newFollowed(t, "").child
	tests := []struct {
		name string
		run  func() error
	}{
		{"whole", func() error { _, err := Exec{}.Run(ctx, cmd); return err }},
		{"streamed", func() error { _, err := Exec{}.Stream(ctx, cmd, Output{}); return err }},
		{"streamed through a file", func() error { _, err := Exec{}.StreamFile(ctx, cmd, FileOutput{File: log}); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()

			if !errors.Is(err, ErrNotStarted) || !errors.Is(err, context.Canceled) || errors.Is(err, ErrNotFound) {
				t.Errorf("a run of an ended context = %v, want ErrNotStarted and context.Canceled, never started", err)
			}
		})
	}
}

func TestACommandInAFolderHasItsPWD(t *testing.T) {
	tests := []struct {
		name string
		cmd  Command
		want []string
	}{
		{"names Dir", Command{Dir: "/srv/infra", Env: []string{"HOME=/home/acme"}}, []string{"HOME=/home/acme", "PWD=/srv/infra"}},
		{"replaces one given", Command{Dir: "/srv/infra", Env: []string{"PWD=/elsewhere", "HOME=/home/acme"}}, []string{"HOME=/home/acme", "PWD=/srv/infra"}},
		{"adds none with no Dir", Command{Env: []string{"HOME=/home/acme"}}, []string{"HOME=/home/acme"}},
		{"is empty, never nil, with none", Command{}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.cmd.environ()
			if !slices.Equal(got, tt.want) || got == nil {
				t.Errorf("environ() of %+v = %#v, want %#v", tt.cmd, got, tt.want)
			}
		})
	}
}
