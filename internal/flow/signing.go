package flow

import (
	"context"
	"errors"

	"github.com/leeovery/terrace/internal/terminal"
)

// signing is a sign-in a follower has under way: its try, how to stop it,
// and done, which closes once it has returned.
type signing struct {
	try    int
	cancel context.CancelFunc
	done   chan struct{}
}

// signInNews is word of try's sign-in: the link and code it shows, or its
// end, and how it ended.
type signInNews struct {
	try    int
	device *DeviceSignIn
	ended  bool
	err    error
}

// keepSigningIn starts the view's sign-in where it wants one, and stops the
// one under way where the view no longer does: the sign-in landed, from
// this view or another (5.5.5), or the run ended or was cancelled.
func (f *Follower) keepSigningIn(ctx context.Context) {
	v := f.View
	if f.signing != nil && !v.SigningIn() {
		f.stopSigningIn()
	}
	if f.signing != nil || f.SignIn == nil || !f.caughtUp || !v.WantsSignIn() {
		return
	}
	try := v.StartSignIn()
	ctx, cancel := context.WithCancel(ctx)
	s := &signing{try: try, cancel: cancel, done: make(chan struct{})}
	f.signing = s
	profile := v.SignInProfile()
	go func() {
		defer close(s.done)
		err := f.SignIn(ctx, profile, func(d DeviceSignIn) { f.tell(ctx, signInNews{try: try, device: &d}) })
		f.tell(ctx, signInNews{try: try, ended: true, err: err})
	}()
}

// tell gives n to the follower, unless its sign-in has been stopped.
func (f *Follower) tell(ctx context.Context, n signInNews) {
	select {
	case f.news <- n:
	case <-ctx.Done():
	}
}

// stopSigningIn stops the sign-in under way, where there's one, and waits
// for it: it asks the cloud no more, and the run goes on waiting for the
// sign-in where nothing else has landed it.
func (f *Follower) stopSigningIn() {
	if f.signing == nil {
		return
	}
	f.signing.cancel()
	<-f.signing.done
	f.signing = nil
}

// heard takes news of the view's sign-in, and draws what it changed.
func (f *Follower) heard(n signInNews) error {
	v := f.View
	switch {
	case n.device != nil:
		v.SignInShown(n.try, *n.device)
	case n.ended:
		if f.signing != nil && f.signing.try == n.try {
			<-f.signing.done
			f.signing = nil
		}
		if errors.Is(n.err, context.Canceled) {
			return nil
		}
		v.SignInEnded(n.try, n.err, f.Now())
	}
	return f.draw(nil)
}

// signInKey takes a key at the sign-in: s starts a new one where the last
// came to nothing; and r, as the click was the first answer and no reject
// lands now (4.4.10), puts Ctrl-C's question up, whose cancel stops the
// run (4.8.3). d opens nothing until the drill-down is built.
func (f *Follower) signInKey(k terminal.Key) error {
	v := f.View
	switch {
	case k.Kind != terminal.KeyRune:
		return nil
	case k.Rune == 's' && v.SignInAgain():
	case k.Rune == 'r':
		v.PutQuestion()
	default:
		return nil
	}
	return f.draw(nil)
}
