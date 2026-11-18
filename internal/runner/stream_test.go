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

// fakeGroup records the signals it's sent, and refuses them once gone.
type fakeGroup struct {
	mu   sync.Mutex
	got  []syscall.Signal
	gone bool
}

func (g *fakeGroup) Signal(sig syscall.Signal) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.gone {
		return syscall.ESRCH
	}
	g.got = append(g.got, sig)
	return nil
}

func (g *fakeGroup) signals() []syscall.Signal {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.got)
}

// stopping runs stop on g in the bubble, and gives what it returns once
// done closes.
func stopping(ctx context.Context, g signaller, done <-chan struct{}) <-chan []syscall.Signal {
	sent := make(chan []syscall.Signal)
	go func() { sent <- stop(ctx, g, done, Grace) }()
	return sent
}

func TestStopSendsNothingToARunThatEndsByItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &fakeGroup{}
		done := make(chan struct{})
		sent := stopping(t.Context(), g, done)

		close(done)

		if got := <-sent; got != nil {
			t.Errorf("stop sent %v to a run that ended by itself, want nothing", got)
		}
	})
}

func TestStopInterruptsTheGroupAsItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &fakeGroup{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := stopping(ctx, g, done)

		cancel()
		synctest.Sleep(Grace - time.Nanosecond)
		got := g.signals()
		close(done)

		want := []syscall.Signal{syscall.SIGINT}
		if !slices.Equal(got, want) {
			t.Errorf("signals sent within the grace = %v, want %v", got, want)
		}
		if returned := <-sent; !slices.Equal(returned, want) {
			t.Errorf("stop returned %v, want %v", returned, want)
		}
	})
}

func TestStopKillsTheGroupOnceTheGraceIsOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &fakeGroup{}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := stopping(ctx, g, done)

		cancel()
		synctest.Sleep(Grace)
		close(done)

		want := []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}
		if got := <-sent; !slices.Equal(got, want) {
			t.Errorf("stop sent %v once the grace was over, want %v", got, want)
		}
	})
}

// A run that ended as its context did, before the interrupt reached it,
// was sent nothing, so it can still read as the success it was.
func TestStopCountsNoSignalAGoneGroupRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := &fakeGroup{gone: true}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		sent := stopping(ctx, g, done)

		cancel()
		synctest.Wait()
		close(done)

		if got := <-sent; len(got) != 0 {
			t.Errorf("stop reported %v sent to a group that was gone, want none", got)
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
