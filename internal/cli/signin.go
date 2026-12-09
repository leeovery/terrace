package cli

import (
	"context"
	"errors"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/handoff"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// SignIns starts the delete sign-in's device sign-ins, as the cloud does.
type SignIns interface {
	StartSignIn(ctx context.Context, name config.ProfileName) (cloud.DeviceSignIn, error)
}

const (
	// handOffWithin is how long a view keeps trying to hand the sign-in's
	// keys to a run that isn't listening yet: the run's process listens
	// within a second of the click landing.
	handOffWithin = 5 * time.Second
	// handOffEvery is how often it tries.
	handOffEvery = 250 * time.Millisecond
	// checkTries is how many times a view hands over keys the run couldn't
	// check with AWS, while they last, and checkEvery how far apart: a
	// blip at AWS shouldn't cost the person another sign-in.
	checkTries = 3
	checkEvery = 2 * time.Second
)

// signingIn is how a view in the person's terminal does run's delete
// sign-in (5.5.5, 5.5.8): it starts the cloud's device sign-in for the
// profile, records that one is under way, shows its link and code, waits
// for the person to approve it, and hands the keys it took to the run's
// process over the run's socket. The link, the code and the keys stay in
// this process: the record holds only that a sign-in is under way. A
// failure the record reported beside that, of a write that took, goes to
// warn, as the view goes on (9.3.5). nil where the command has no cloud to
// sign in with.
func (c commands) signingIn(run *record.Run, warn func(warning)) func(context.Context, config.ProfileName, func(flow.DeviceSignIn)) error {
	if c.deps.SignIns == nil {
		return nil
	}
	return func(ctx context.Context, profile config.ProfileName, shown func(flow.DeviceSignIn)) error {
		d, err := c.deps.SignIns.StartSignIn(ctx, profile)
		if err != nil {
			return c.cameToNothing(ctx, profile, err)
		}
		if goes, err := c.signInStarted(ctx, run, profile, d, warn); !goes || err != nil {
			return err
		}
		shown(flow.DeviceSignIn{Link: d.Link, BaseLink: d.BaseLink, Code: d.Code, ExpiresAt: d.ExpiresAt})
		keys, err := d.Wait(ctx)
		if err != nil {
			return c.cameToNothing(ctx, profile, err)
		}
		return c.cameToNothing(ctx, profile, handOff(ctx, handoff.Folder(run.Dir()), keys, c.deps.Now))
	}
}

// signInStarted records sign-in d to profile under way on run: who it's
// for, what the run deletes, and when its code expires (5.5.8). It reports
// whether the sign-in goes on: on a run that no longer waits for it, its
// own events say why, and the sign-in stops.
func (c commands) signInStarted(ctx context.Context, run *record.Run, profile config.ProfileName, d cloud.DeviceSignIn, warn func(warning)) (bool, error) {
	st, err := runs.State(ctx, run)
	if err != nil {
		return false, c.cameToNothing(ctx, profile, err)
	}
	var deletes []seam.Deletion
	if st.Summary != nil {
		deletes = st.Summary.Deletions()
	}
	_, err = run.Write(ctx, seam.SignInStarted{User: string(profile), Deletes: deletes, CodeExpiresAt: d.ExpiresAt})
	met, recorded := record.Apart(err)
	if recorded != nil {
		warn(warning{err: recorded})
	}
	if _, refused := errors.AsType[*record.RefusedError](met); refused {
		return false, nil
	}
	if met != nil {
		return false, c.cameToNothing(ctx, profile, met)
	}
	return true, nil
}

// handOff hands keys to the run listening in dir, trying again for a few
// seconds while it isn't listening yet, and a few times, while the keys
// last by now, where it couldn't check them with AWS. Once the run
// listens, its own check of the keys takes as long as it takes.
func handOff(ctx context.Context, dir string, keys cloud.Keys, now func() time.Time) error {
	giveUp, checks := time.Now().Add(handOffWithin), 1
	for {
		err := handoff.Send(ctx, dir, keys)
		pause := handOffEvery
		switch {
		case errors.Is(err, handoff.ErrNotListening) && time.Now().Before(giveUp):
		case refusedAs(err, handoff.RefusedUnchecked) && checks < checkTries && keys.Live(now()):
			checks++
			pause = checkEvery
		default:
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

// refusedAs reports whether err is the run refusing keys for why.
func refusedAs(err error, why handoff.Refusal) bool {
	refused, ok := errors.AsType[*handoff.RefusedError](err)
	return ok && refused.Why == why
}

// cameToNothing is how a sign-in to profile that met err came to nothing,
// as its view words it: nil where err is, or where the run no longer waits
// for the sign-in, whose own events say why; ctx's error where it ended.
func (c commands) cameToNothing(ctx context.Context, profile config.ProfileName, err error) error {
	if err == nil || ctx.Err() != nil {
		return ctx.Err()
	}
	end := flow.SignInFailed
	switch {
	case errors.Is(err, cloud.ErrCodeExpired):
		end = flow.SignInExpired
	case errors.Is(err, cloud.ErrSignInDenied):
		end = flow.SignInDenied
	case errors.Is(err, cloud.ErrRoleRefused):
		end = flow.SignInWrongUser
	}
	if end != flow.SignInFailed {
		return &flow.SignInError{End: end}
	}
	if refusedAs(err, handoff.RefusedNotWaiting) {
		return nil
	}
	return &flow.SignInError{End: flow.SignInFailed, Why: c.signInFailure(profile, err), Left: leftAfter(err)}
}

// leftAfter is what's left after a sign-in that failed with err: nothing
// to say of the approval where the run stopped; a run not listening may
// still wait, and listen for a later sign-in, so that's a new code's; the approval, but no new code that mends it, where the profile
// fixes the account or role that didn't match, or names no Identity Center
// sign-in; and otherwise a new code.
func leftAfter(err error) flow.SignInLeft {
	switch {
	case errors.Is(err, handoff.ErrHungUp):
		return flow.SignInLeftNothing
	case errors.Is(err, cloud.ErrNoDeviceSignIn), refusedAs(err, handoff.RefusedAccount), refusedAs(err, handoff.RefusedRole):
		return flow.SignInLeftApproval
	}
	return flow.SignInLeftNewCode
}

// signInFailure words why a sign-in to profile failed.
func (c commands) signInFailure(profile config.ProfileName, err error) string {
	name := string(profile)
	if refused, ok := errors.AsType[*handoff.RefusedError](err); ok {
		switch refused.Why {
		case handoff.RefusedAccount:
			return "it signed in to a different account than " + name + "'s"
		case handoff.RefusedRole:
			return "it signed in as a different role than " + name + "'s"
		case handoff.RefusedUnchecked:
			return "the run couldn't check the sign-in with AWS"
		case handoff.RefusedExpired:
			return "the sign-in had expired by the time the run got it"
		case handoff.RefusedUnrecorded:
			return "the sign-in worked, but the run couldn't save it"
		case handoff.RefusedNotWaiting, handoff.RefusedUnreadable:
		}
		return "the run couldn't read the sign-in"
	}
	switch {
	case errors.Is(err, cloud.ErrNoDeviceSignIn):
		return "profile " + name + " has no Identity Center sign-in set up"
	case errors.Is(err, handoff.ErrNotListening):
		return "the run didn't take the sign-in"
	case errors.Is(err, handoff.ErrHungUp):
		return "the run stopped before it got the sign-in"
	}
	return oneLine(err, voice{zone: c.deps.Now().Location()})
}
