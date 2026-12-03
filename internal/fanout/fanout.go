// Package fanout runs independent tasks at once, a few at a time, each
// writing its own result, until they're all done or the caller gives up.
package fanout

import (
	"context"
	"sync"
)

// Each calls do with each index from 0 to n-1, at most limit at once, each
// on a goroutine of its own, and returns once every call it began has
// returned. Each call writes its own index's result, so results keep their
// indexes' order however the calls finish, and a call's failure is its
// own: the others run on. Its error is that of the failed call with the
// lowest index; or, where ctx ended before every call began, ctx's: no
// call begins once it has.
func Each(ctx context.Context, n, limit int, do func(ctx context.Context, i int) error) error {
	errs := make([]error, n)
	// Holds a slot for each call under way, so no more than limit run.
	slots := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	begun := 0
	for i := range n {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		begun++
		wg.Go(func() {
			defer func() { <-slots }()
			errs[i] = do(ctx, i)
		})
	}
	wg.Wait()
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
