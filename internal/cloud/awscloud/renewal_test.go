package awscloud

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

// A sign-in's renewal is held by one caller at a time: the next waits
// until it's let go, or until its own context ends; another sign-in's is
// held apart.
func TestASignInsRenewalIsHeldByOneCallerAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r renewals
		release, err := r.hold(t.Context(), "/cache/acme.json")
		if err != nil {
			t.Fatal(err)
		}
		if other, err := r.hold(t.Context(), "/cache/legacy.json"); err != nil {
			t.Errorf("another sign-in's hold = %v, want it held at once", err)
		} else {
			other()
		}

		gaveUp, cancel := context.WithCancel(t.Context())
		var gaveUpErr error
		go func() { _, gaveUpErr = r.hold(gaveUp, "/cache/acme.json") }()
		held := make(chan struct{})
		go func() {
			next, err := r.hold(t.Context(), "/cache/../cache/acme.json")
			if err == nil {
				next()
			}
			close(held)
		}()
		synctest.Wait()
		select {
		case <-held:
			t.Fatal("the next caller held the renewal while the first held it")
		default:
		}

		cancel()
		synctest.Wait()
		release()
		<-held

		if !errors.Is(gaveUpErr, context.Canceled) {
			t.Errorf("the hold of a caller whose context ended = %v, want %v", gaveUpErr, context.Canceled)
		}
	})
}
