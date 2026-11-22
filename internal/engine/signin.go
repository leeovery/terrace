package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/handoff"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// ErrNoSignInKeys is a round that needs the delete sign-in's keys to
// apply, as its plan deletes, where the run holds none that are live: its
// record says the sign-in landed with no keys taken, or the keys of an
// earlier round lapsed before its click came.
var ErrNoSignInKeys = errors.New("the round needs the delete sign-in's keys, and the run holds none that are live")

// signIn is the delete sign-in's keys the run took, which the handoff's
// goroutine takes them on, and what recording the sign-in reported beside
// it, for Run to give.
type signIn struct {
	mu      sync.Mutex
	keys    cloud.Keys
	trouble error
}

func (s *signIn) hold(k cloud.Keys) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = k
}

// drop lets the keys go: the run holds them no more.
func (s *signIn) drop() { s.hold(cloud.Keys{}) }

// live is the keys held, where they last beyond now.
func (s *signIn) live(now time.Time) (cloud.Keys, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys, s.keys.Live(now)
}

// keep keeps err, what recording the sign-in reported beside it.
func (s *signIn) keep(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trouble = errors.Join(s.trouble, err)
}

// kept is what recording the sign-in reported beside it, given once.
func (s *signIn) kept() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.trouble
	s.trouble = nil
	return err
}

// door is the run's handoff, open while the run waits for the delete
// sign-in: stop calls off its Serve, and done gives what Serve returned.
// taken is whether it has taken a set of keys, which only its Serve's
// goroutine reads or sets.
type door struct {
	h     Handoff
	stop  context.CancelFunc
	done  chan error
	taken bool
}

// openDoor listens for the delete sign-in's keys in a folder of the run's
// own, where the run doesn't already, until ctx ends or closeDoor.
func (l *life) openDoor(ctx context.Context) error {
	if l.door != nil {
		return nil
	}
	h, err := l.listen(handoff.Folder(l.run.Dir()))
	if err != nil {
		return fmt.Errorf("listen for the delete sign-in: %w", err)
	}
	ctx, stop := context.WithCancel(ctx)
	d := &door{h: h, stop: stop, done: make(chan error, 1)}
	go func() {
		d.done <- h.Serve(ctx, func(ctx context.Context, k cloud.Keys) error { return l.take(ctx, d, k) })
	}()
	l.door = d
	return nil
}

// listen listens for the sign-in's keys in dir, as the engine's Listen
// does, or handoff.Listen where it has none.
func (l *life) listen(dir string) (Handoff, error) {
	if l.e.Listen != nil {
		return l.e.Listen(dir)
	}
	h, err := handoff.Listen(dir)
	if err != nil {
		return nil, err
	}
	return h, nil
}

// closeDoor stops listening for the sign-in's keys at once: a set being
// checked is dropped, its peer hung up on, and one that has been taken is
// held by the time it returns.
func (l *life) closeDoor() {
	if l.door == nil {
		return
	}
	l.door.stop()
	l.keep(l.door.h.Close())
	l.keep(<-l.door.done)
	l.keep(l.signIn.kept())
	l.door = nil
}

// take checks keys a view in the person's terminal sent through d, and
// where they're live and AWS says they act as the delete sign-in profile's
// permission set in its account, records the sign-in done, then holds them
// (5.5.8): whoever sent them, only keys that can already delete unlock the
// run (5.5.2). It refuses others, saying why, leaving the run as it was,
// and keys sent once the run no longer waits for the sign-in, or once d
// has taken a set. A run that stops as the keys are checked is ctx's
// error, and its peer is hung up on.
func (l *life) take(ctx context.Context, d *door, k cloud.Keys) error {
	if d.taken {
		return &handoff.RefusedError{Why: handoff.RefusedNotWaiting}
	}
	if !k.Live(l.e.now()) {
		return &handoff.RefusedError{Why: handoff.RefusedExpired}
	}
	if err := l.checkKeys(ctx, k); err != nil {
		return err
	}
	_, err := l.run.SignIn(ctx, string(l.spec.DeleteSignIn.Profile))
	met, recorded := record.Apart(err)
	l.signIn.keep(recorded)
	if _, ok := errors.AsType[*record.NotWaitingError](met); ok {
		return &handoff.RefusedError{Why: handoff.RefusedNotWaiting}
	}
	if met != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if met != nil {
		l.signIn.keep(fmt.Errorf("record the delete sign-in: %w", met))
		return &handoff.RefusedError{Why: handoff.RefusedUnrecorded}
	}
	d.taken = true
	l.signIn.hold(k)
	return nil
}

// keyed is round r's apply's keys, where it applies with the delete
// sign-in's, in the region the sign-in's profile names.
func (l *life) keyed(r *round) *terragrunt.Keyed {
	if r.keys == nil {
		return nil
	}
	return &terragrunt.Keyed{Keys: *r.keys, Region: l.spec.DeleteSignIn.Region}
}

// checkKeys asks AWS whose keys k are, and is a *handoff.RefusedError
// where they aren't the delete sign-in's, or AWS couldn't say.
func (l *life) checkKeys(ctx context.Context, k cloud.Keys) error {
	want := l.spec.DeleteSignIn
	id, err := l.e.Logins.Identity(ctx, cloud.KeyCredentials(k))
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return &handoff.RefusedError{Why: handoff.RefusedUnchecked}
	case want.Account == "" || id.Account != want.Account:
		return &handoff.RefusedError{Why: handoff.RefusedAccount}
	case want.PermissionSet == "" || id.PermissionSet != want.PermissionSet:
		return &handoff.RefusedError{Why: handoff.RefusedRole}
	}
	return nil
}
