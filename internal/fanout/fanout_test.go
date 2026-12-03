package fanout_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/fanout"
)

// inFlight counts the calls under way, and the most there ever were.
type inFlight struct {
	now, most atomic.Int32
}

func (f *inFlight) begin() {
	n := f.now.Add(1)
	for {
		most := f.most.Load()
		if n <= most || f.most.CompareAndSwap(most, n) {
			return
		}
	}
}

func (f *inFlight) end() { f.now.Add(-1) }

// Each calls every index once, each result in its own index's place
// however the calls finish, never more than the limit at once: seven calls
// of a second, four at a time, take two seconds.
func TestEachRunsEveryIndexAFewAtATimeInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var flight inFlight
		got := make([]int, 7)
		start := time.Now()

		err := fanout.Each(t.Context(), len(got), 4, func(_ context.Context, i int) error {
			flight.begin()
			defer flight.end()
			time.Sleep(time.Second - time.Duration(i)*time.Millisecond)
			got[i] = i * 10
			return nil
		})

		if err != nil {
			t.Fatalf("Each() error = %v", err)
		}
		if want := []int{0, 10, 20, 30, 40, 50, 60}; !slices.Equal(got, want) {
			t.Errorf("Each() results = %v, want %v", got, want)
		}
		if most := flight.most.Load(); most != 4 {
			t.Errorf("Each() ran %d at once at most, want 4", most)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("Each() took %v for seven one-second calls four at a time, want 2s at most", took)
		}
	})
}

// A call's failure is its own: the others run on, and Each's error is the
// failed call's with the lowest index, though a later one failed first.
func TestEachKeepsEachFailureToItsOwnCall(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second, fourth := errors.New("the second's config can't be read"), errors.New("the fourth's")
		fails := map[int]error{1: second, 3: fourth}
		var (
			mu   sync.Mutex
			done []int
		)

		err := fanout.Each(t.Context(), 6, 6, func(_ context.Context, i int) error {
			time.Sleep(time.Duration(10-i) * time.Second)
			mu.Lock()
			defer mu.Unlock()
			done = append(done, i)
			return fails[i]
		})

		if !errors.Is(err, second) {
			t.Errorf("Each() error = %v, want the second call's, %v", err, second)
		}
		slices.Sort(done)
		if want := []int{0, 1, 2, 3, 4, 5}; !slices.Equal(done, want) {
			t.Errorf("Each() ran %v to their end, want %v", done, want)
		}
	})
}

// The caller's ctx ending begins no more calls, ends those under way, and
// is Each's error.
func TestEachStopsAsItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var begun atomic.Int32
		time.AfterFunc(time.Second, cancel)

		err := fanout.Each(ctx, 7, 4, func(ctx context.Context, _ int) error {
			begun.Add(1)
			<-ctx.Done()
			return ctx.Err()
		})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Each() error = %v, want context.Canceled", err)
		}
		if n := begun.Load(); n != 4 {
			t.Errorf("Each() began %d calls, want the 4 under way as its context ended, and no more", n)
		}
	})
}

// No calls is nothing to do.
func TestEachOfNoneDoesNothing(t *testing.T) {
	err := fanout.Each(t.Context(), 0, 4, func(context.Context, int) error {
		t.Error("Each(0) called do")
		return nil
	})
	if err != nil {
		t.Errorf("Each(0) error = %v, want none", err)
	}
}

// A call that panics doesn't end the process from its own goroutine, and
// no call queued behind it begins: Each waits for the calls under way,
// then panics on its caller's goroutine with the call's value and the
// stack it panicked on, so the caller's recover sees it. As an error, the
// panic reads as its value, then that stack, so a crash it ends in says
// where it happened.
func TestEachPanicsOnItsCallersGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var begun, finished atomic.Int32
		defer func() {
			p, ok := recover().(*fanout.PanicError)
			if !ok || p.Value != "a broken call" || !strings.Contains(string(p.Stack), "panicsAt") {
				t.Errorf("Each() panicked with %v, want a *fanout.PanicError of the call's value and its stack", p)
			}
			if ok && (!strings.HasPrefix(p.Error(), "a broken call\n\ngoroutine ") || !strings.Contains(p.Error(), "panicsAt")) {
				t.Errorf("the panic as an error reads %q, want its value, then the stack it panicked on", p.Error())
			}
			if b, f := begun.Load(), finished.Load(); b != 2 || f != 1 {
				t.Errorf("Each() began %d calls and finished %d besides the panic, want 2 begun, the one under way beside it finished, none queued begun", b, f)
			}
		}()

		_ = fanout.Each(t.Context(), 6, 2, func(_ context.Context, i int) error {
			begun.Add(1)
			if i == 1 {
				panicsAt()
			}
			time.Sleep(time.Second)
			finished.Add(1)
			return nil
		})
		t.Error("Each() returned, want it to panic")
	})
}

// A panic caught on its goroutine keeps that goroutine's stack; caught
// again on another, as it's carried on, it keeps the first.
func TestCaughtKeepsTheStackThePanicHappenedOn(t *testing.T) {
	first := func() (p *fanout.PanicError) {
		defer func() { p = fanout.Caught(recover()) }()
		panicsAt()
		return nil
	}()

	again := func() (p *fanout.PanicError) {
		defer func() { p = fanout.Caught(recover()) }()
		panic(first)
	}()

	if again != first || !strings.Contains(string(first.Stack), "panicsAt") {
		t.Errorf("Caught() again = %p, want the first %p, its stack holding panicsAt", again, first)
	}
}

func panicsAt() { panic("a broken call") }

// What a recovered value was panicked with is a carried panic's value, and
// any other value itself.
func TestValueOfIsWhatWasPanickedWith(t *testing.T) {
	tests := []struct {
		name string
		v    any
	}{
		{"a value", "a broken call"},
		{"a panic carried from another goroutine", &fanout.PanicError{Value: "a broken call", Stack: []byte("goroutine 7 [running]:")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fanout.ValueOf(tt.v); got != "a broken call" {
				t.Errorf("ValueOf(%v) = %v, want %q", tt.v, got, "a broken call")
			}
		})
	}
}
