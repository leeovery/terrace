// Package fanout runs independent tasks at once, a few at a time, each
// writing its own result, until they're all done or the caller gives up.
package fanout

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// Each calls do with each index from 0 to n-1, at most limit at once, each
// on a goroutine of its own, and returns once every call it began has
// returned. Each call writes its own index's result, so results keep their
// indexes' order however the calls finish, and a call's failure is its
// own: the others run on. Its error is that of the failed call with the
// lowest index; or, where ctx ended before every call began, ctx's: no
// call begins once it has. A call that panics doesn't take the process
// down from a goroutine of its own, and no call begins after it: once
// every call under way has returned, Each panics on its caller's goroutine
// with a *PanicError, the lowest index's, so the caller's recover, and its
// deferred calls, see it.
func Each(ctx context.Context, n, limit int, do func(ctx context.Context, i int) error) error {
	errs := make([]error, n)
	panics := make([]*PanicError, n)
	var panicked atomic.Bool
	// Holds a slot for each call under way, so no more than limit run.
	slots := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	begun := 0
	for i := range n {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil || panicked.Load() {
			break
		}
		begun++
		wg.Go(func() {
			defer func() { <-slots }()
			defer func() {
				if v := recover(); v != nil {
					panics[i] = Caught(v)
					panicked.Store(true)
				}
			}()
			errs[i] = do(ctx, i)
		})
	}
	wg.Wait()
	for _, p := range panics {
		if p != nil {
			panic(p)
		}
	}
	for _, err := range errs[:begun] {
		if err != nil {
			return err
		}
	}
	if begun < n {
		return ctx.Err()
	}
	return nil
}

// PanicError is a panic carried from the goroutine it happened on to
// another, which panics with it: the value panicked with, and the stack
// of the goroutine that panicked, which the other doesn't hold.
type PanicError struct {
	Value any
	Stack []byte
}

// Error is the value panicked with alone: the stack is for a crash's
// report, not a line of an error.
func (e *PanicError) Error() string { return fmt.Sprint(e.Value) }

// Unwrap is the value panicked with, where it's an error.
func (e *PanicError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// Caught is v, recovered by a deferred call on the goroutine that
// panicked, as a *PanicError holding that goroutine's stack. A v that's
// already a *PanicError is kept as it is: its stack is the first panic's.
func Caught(v any) *PanicError {
	if p, ok := v.(*PanicError); ok {
		return p
	}
	return &PanicError{Value: v, Stack: debug.Stack()}
}
