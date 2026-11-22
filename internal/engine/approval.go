package engine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// approve has round r approved where it must be, and begins its apply, and
// is how the run closes instead, or "": a round that needs nothing begins
// at once, but a plan's offer, which always asks (4.7.2). Otherwise it asks
// at the round's level and waits on the record for the answer (4.4), for
// the delete sign-in where the question asks for it, then where the round
// applies with the apply profile, for its login to work (4.4.7). A round
// whose plan needs the sign-in applies with its keys (6.1.1): those of an
// earlier round where they're live as it asks, which it then asks only
// the click for (4.5.8).
func (l *life) approve(ctx context.Context, r *round) (seam.State, error) {
	if r.need == seam.NeedNone && !l.offers(r) {
		return l.startApply(ctx, r)
	}
	r.keyed = r.need == seam.NeedClickAndSignin
	asks := r.need
	if _, live := l.signIn.live(l.e.now()); r.keyed && live {
		asks = seam.NeedClick
	}
	q := seam.ApprovalWaiting{Round: r.n, Needs: asks, ExpiresAt: r.expiresAt}
	if asks == seam.NeedClickAndSignin {
		q.SignInMissing, q.SignIn = !l.spec.DeleteSignIn.SetUp(), l.spec.DeleteSignIn.Profile
	}
	st, err := l.record(ctx, q)
	if err != nil {
		return interrupted(err)
	}
	end, err := l.wait(ctx, l.approved)
	l.closeDoor()
	if end != "" || err != nil {
		return end, err
	}
	if r.keyed {
		return l.startApply(ctx, r)
	}
	if end, err := l.holdForLogin(ctx, st.Question); end != "" || err != nil {
		return end, err
	}
	return l.startApply(ctx, r)
}

// offers reports whether round r is a plan's offer: its first round, whose
// question stands for watch and approve until its plan expires, whoever
// started it (4.7.7, 4.7.8).
func (l *life) offers(r *round) bool { return l.st.Verb == config.VerbPlan && r.n == 1 }

// approved is whether the run's question has been approved: its click
// landed, and where the question asks for it, the delete sign-in, which
// the run listens for once the click lands, and which only the keys it
// takes record (5.5.8). Where the sign-in isn't set up, none can approve
// it (5.1.6).
func (l *life) approved(ctx context.Context, st record.RunState) (bool, error) {
	if st.State == seam.StateSigningIn {
		return false, l.openDoor(ctx)
	}
	return st.State == st.ApplyState(), nil
}

// holdForLogin checks the apply profile's login just before an approved
// round applies (4.4.7). Where it has expired, the run holds question q's
// click, and checks again every loginEvery until it works, or the run ends
// or its plan expires. Credentials the environment has, where the tier
// names no profile, have no login to check or command to give.
func (l *life) holdForLogin(ctx context.Context, q seam.Question) (seam.State, error) {
	profile := l.applyProfile()
	if profile == "" {
		return "", nil
	}
	if live, err := l.loggedIn(ctx, profile); live || err != nil {
		return "", err
	}
	if _, err := l.record(ctx, seam.ClickHeld{Question: q, Profile: profile}); err != nil {
		return interrupted(err)
	}
	next := l.e.now().Add(loginEvery)
	return l.wait(ctx, func(ctx context.Context, _ record.RunState) (bool, error) {
		if l.e.now().Before(next) {
			return false, nil
		}
		next = l.e.now().Add(loginEvery)
		return l.loggedIn(ctx, profile)
	})
}

// loggedIn reports whether profile's login works. One the cloud says
// signing in mends, a sign-in expired or no longer accepted, doesn't, and
// the click holds for it. Credentials signing in can't mend, as a profile
// the AWS config lacks or static keys refused, are the error, which fails
// the run naming the profile. Any other answer, as the cloud out of reach,
// holds nothing back, and the apply says what it meets.
func (l *life) loggedIn(ctx context.Context, profile config.ProfileName) (bool, error) {
	_, err := l.e.Logins.Identity(ctx, cloud.ProfileCredentials(profile))
	if ctx.Err() != nil {
		return false, l.stop(ctx)
	}
	signedOut, ok := errors.AsType[*cloud.SignedOutError](err)
	switch {
	case !ok:
		return true, nil
	case signedOut.Login == "":
		return false, fmt.Errorf("check the apply profile's login: %w", err)
	}
	return false, nil
}

// wait waits until ready says the run, as its record stands, may go on:
// for its question's answer, its sign-in, or a held click's login. It reads
// the record each time something lands on it and each tick, and the record,
// read, expires a question whose plan has lapsed by the wall clock (4.4.4).
// A run that ends, expired or answered no, or is cancelled meanwhile closes
// as it says (4.8.3).
func (l *life) wait(ctx context.Context, ready func(context.Context, record.RunState) (bool, error)) (seam.State, error) {
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		st, err := l.state(ctx)
		if err != nil {
			return "", err
		}
		if end := endOf(st); end != "" {
			return end, nil
		}
		if ok, err := ready(ctx, st); ok || err != nil {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", l.stop(ctx)
		case <-l.watch.changed:
		case <-ticker.C:
		}
	}
}
