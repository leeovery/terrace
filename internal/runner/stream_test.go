package runner

import (
	"context"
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
type fakeProcess struct {
	mu   sync.Mutex
	got  []syscall.Signal
	gone bool
}

func (p *fakeProcess) Signal(sig syscall.Signal) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return syscall.ESRCH
	}
	p.got = append(p.got, sig)
	return nil
}

func (p *fakeProcess) signals() []syscall.Signal {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

// run is a streamed run's leader and its group, as stop sees them.
type run struct {
	leader, group *fakeProcess
}

func newRun() run { return run{leader: &fakeProcess{}, group: &fakeProcess{}} }

// stopping runs stop on r in the bubble, and gives what it returns once
// done closes.
func (r run) stopping(ctx context.Context, done <-chan struct{}) <-chan []syscall.Signal {
	sent := make(chan []syscall.Signal)
	go func() { sent <- stop(ctx, r.leader, r.group, done, Grace) }()
	return sent
}

func TestStopSendsNothingToARunThatEndsByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		done := make(chan struct{})
		sent := r.stopping(t.Context(), done)

		close(done)

		if got := <-sent; got != nil || r.leader.signals() != nil || r.group.signals() != nil {
			t.Errorf("stop sent %v, the leader %v, the group %v, to a run that ended by itself; want nothing",
				got, r.leader.signals(), r.group.signals())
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

// Once the leader has ended, what it left of its group is killed, though
// the run ended within the grace.
func TestStopKillsWhatsLeftOfTheGroupOnceTheLeaderHasEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRun()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := r.stopping(ctx, done)

		cancel()
		synctest.Wait()
		close(done)

		if got := <-sent; !slices.Equal(got, []syscall.Signal{syscall.SIGINT}) {
			t.Errorf("stop returned %v, want the interrupt alone", got)
		}
		if got, want := r.group.signals(), []syscall.Signal{syscall.SIGKILL}; !slices.Equal(got, want) {
			t.Errorf("the group was sent %v once the leader ended, want %v", got, want)
		}
	})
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

// A run that ended as its context did, before the interrupt reached it,
// was sent nothing, so it can still read as the success it was.
func TestStopCountsNoSignalAGoneLeaderRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := run{leader: &fakeProcess{gone: true}, group: &fakeProcess{gone: true}}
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.ending.Signalled(); got != tt.want {
				t.Errorf("%v.Signalled() = %v, want %v", tt.ending, got, tt.want)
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
