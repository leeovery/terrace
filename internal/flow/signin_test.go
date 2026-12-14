package flow_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terminal"
)

// signIns is a view's sign-ins as a test plays them: each one started
// shows a link and code of its own, the nth CODE-n, then waits for the end
// the test gives it, or for the view to stop it.
type signIns struct {
	mu       sync.Mutex
	started  int
	stopped  int
	profiles []config.ProfileName
	ends     chan error
}

func newSignIns() *signIns { return &signIns{ends: make(chan error)} }

func (s *signIns) signIn(ctx context.Context, profile config.ProfileName, shown func(flow.DeviceSignIn)) error {
	s.mu.Lock()
	s.started++
	n := s.started
	s.profiles = append(s.profiles, profile)
	s.mu.Unlock()
	code := fmt.Sprintf("CODE-%d", n)
	shown(flow.DeviceSignIn{
		Link: "https://device.sso.eu-west-1.amazonaws.com/?user_code=" + code, BaseLink: "https://device.sso.eu-west-1.amazonaws.com/",
		Code: code, ExpiresAt: seamtest.At(14, 20, 0),
	})
	select {
	case err := <-s.ends:
		return err
	case <-ctx.Done():
		s.mu.Lock()
		defer s.mu.Unlock()
		s.stopped++
		return ctx.Err()
	}
}

// counts are how many sign-ins were started and how many stopped.
func (s *signIns) counts() (started, stopped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.started, s.stopped
}

// signInAt is 14:10:30, k7f2's click in, its sign-in under way.
var signInAt = seamtest.At(14, 10, 30)

// signingInView is a follower of k7f2 caught up at 14:10:30, its click in,
// with s's sign-ins, running in the bubble.
func signingInView(t *testing.T, s *signIns) (*following, func() (flow.Ending, error)) {
	t.Helper()
	fw := newFollowing(signInAt)
	fw.f.SignIn = s.signIn
	fw.replay(seamtest.K7F2().Until(signInAt))
	ended := fw.run(t.Context())
	synctest.Wait()
	return fw, ended
}

// press types k at the follower, then waits for it to settle.
func (fw *following) press(k terminal.Key) {
	fw.keys <- k
	synctest.Wait()
}

// 5.5.3, 5.5.5, 5.5.8: once the run waits for the sign-in, the view in the
// person's terminal starts its own, for the question's delete sign-in
// profile, and shows its link and code in the live block alone, the code's
// time counting down, and to enter only a code shown there.
func TestAViewInThePersonsTerminalStartsItsOwnSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw, ended := signingInView(t, s)

		for _, want := range []string{"waiting for your delete sign-in", "code expires in 9m 30s", "acme-prod-delete, with your MFA",
			"https://device.sso.eu-west-1.amazonaws.com/?user_code=CODE-1", "CODE-1", "enter only the code shown here, never one sent to you in chat, even by the agent",
			"r reject   ctrl-c detach"} {
			if !fw.out.shows(want) {
				t.Errorf("the block reads\n%s\nwant %q in it", strings.Join(fw.out.block, "\n"), want)
			}
		}
		if started, _ := s.counts(); started != 1 || s.profiles[0] != "acme-prod-delete" {
			t.Errorf("%d sign-ins started, for %v; want one, for acme-prod-delete", started, s.profiles)
		}
		if strings.Contains(fw.out.settledText(), "CODE-1") {
			t.Errorf("the code settled into the scrollback:\n%s", fw.out.settledText())
		}
		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		fw.press(terminal.Key{Rune: 'd'})
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a detach", end, err)
		}
	})
}

// 5.5.8: a sign-in done hands its keys to the run, which records it: the
// view starts no other meanwhile, and once the sign-in lands, the block
// settles to one line, the time and the sign-in's user.
func TestASignInDoneSettlesAsItLands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw, ended := signingInView(t, s)

		s.ends <- nil
		synctest.Wait()
		if started, _ := s.counts(); started != 1 || !fw.out.shows("waiting for your delete sign-in") {
			t.Fatalf("%d sign-ins started, the block reading %q; want one, waiting for the run to record it", started, fw.out.block)
		}
		fw.events <- flow.Event{Entry: seam.Entry{Time: seamtest.At(14, 11, 0), Event: seam.SignedIn{User: "acme-prod-delete"}}}
		synctest.Wait()

		if !strings.Contains(fw.out.settledText(), "✓ delete sign-in 14:11 · as profile acme-prod-delete") || fw.out.shows("waiting for your delete sign-in") {
			t.Errorf("signed in, the rows settled\n%s\nand the block %q; want the sign-in's line, the block gone", fw.out.settledText(), fw.out.block)
		}
		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// 5.5.6, 5.5.7: a sign-in that came to nothing, its code expired unused or
// approved by a user who can't use the delete sign-in's profile, keeps the
// approval, says how, and starts no other until s starts one, with a new link
// and code.
func TestASignInThatCameToNothingStartsAgainWithS(t *testing.T) {
	tests := []struct {
		name string
		err  *flow.SignInError
		says []string
	}{
		{"the code expired", &flow.SignInError{End: flow.SignInExpired}, []string{"code expired 14:20",
			"The code expired before anyone used it. Your approval still counts until 15:02: press s for a new code."}},
		{"a failure a new code can mend", &flow.SignInError{End: flow.SignInFailed, Why: "the run couldn't read it"}, []string{"failed 14:10",
			"The delete sign-in failed: the run couldn't read it. Your approval still counts until 15:02: press s for a new code."}},
		{"the wrong user", &flow.SignInError{End: flow.SignInWrongUser}, []string{"wrong user 14:10",
			"That sign-in was for a user who can't use profile acme-prod-delete, so it doesn't count.",
			"To sign in as a user who can, sign out of the AWS access portal in your browser, then press s for a new code, " +
				"or press s and open the new link in a private window. Your approval still counts until 15:02."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSignIns()
				fw, ended := signingInView(t, s)

				s.ends <- tt.err
				synctest.Wait()
				says := append(tt.says, "s sign in again")
				for _, want := range says {
					if !fw.out.reads(want) {
						t.Errorf("the block reads\n%s\nwant %q in it", strings.Join(fw.out.block, "\n"), want)
					}
				}
				if started, _ := s.counts(); started != 1 || fw.out.shows("CODE-1") {
					t.Errorf("%d sign-ins started, the block reading %q; want one, its code gone", started, fw.out.block)
				}

				fw.press(terminal.Key{Rune: 's'})
				if started, _ := s.counts(); started != 2 || !fw.out.shows("CODE-2") || fw.out.shows("s sign in again") {
					t.Errorf("after s, %d sign-ins started, the block reading %q; want a second, with its own code", started, fw.out.block)
				}
				fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
				fw.press(terminal.Key{Rune: 'd'})
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// 5.5.6: a sign-in that came to nothing in a way no new code mends offers
// none, and s starts nothing; where the run itself stopped, or no longer
// waits for a sign-in, nothing is said of the approval.
func TestASignInNoNewCodeMendsOffersNone(t *testing.T) {
	tests := []struct {
		name string
		err  *flow.SignInError
		says string
	}{
		{"a profile that fixes another account", &flow.SignInError{End: flow.SignInFailed, Why: "it signed in to a different account than acme-prod-delete's", Left: flow.SignInLeftApproval},
			"The delete sign-in failed: it signed in to a different account than acme-prod-delete's. Your approval still counts until 15:02."},
		{"the run gone", &flow.SignInError{End: flow.SignInFailed, Why: "the run stopped before the delete sign-in reached it", Left: flow.SignInLeftNothing},
			"The delete sign-in failed: the run stopped before the delete sign-in reached it."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := newSignIns()
				fw, ended := signingInView(t, s)

				s.ends <- tt.err
				synctest.Wait()
				block := strings.Join(fw.out.block, "\n")
				if !fw.out.reads(tt.says) || fw.out.reads(tt.says+" Your") || fw.out.shows("s sign in again") || !fw.out.shows("r reject") {
					t.Errorf("the block reads\n%s\nwant %q, then nothing, and no s to sign in again", block, tt.says)
				}
				fw.press(terminal.Key{Rune: 's'})
				if started, _ := s.counts(); started != 1 {
					t.Errorf("after s, %d sign-ins started, want none more than the first", started)
				}
				fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
				fw.press(terminal.Key{Rune: 'd'})
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// 5.5.5: of two views each signing in, the first to finish unlocks the
// run, and the other's sign-in stops as it lands.
func TestTheFirstSignInToLandClearsTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first, second := newSignIns(), newSignIns()
		one, endOne := signingInView(t, first)
		two, endTwo := signingInView(t, second)

		first.ends <- nil
		synctest.Wait()
		landed := flow.Event{Entry: seam.Entry{Time: seamtest.At(14, 11, 0), Event: seam.SignedIn{User: "acme-prod-delete"}}}
		one.events <- landed
		two.events <- landed
		synctest.Wait()

		if _, stopped := second.counts(); stopped != 1 {
			t.Errorf("the second view's sign-in stopped %d times as the first landed, want once", stopped)
		}
		for _, fw := range []*following{one, two} {
			if !strings.Contains(fw.out.settledText(), "✓ delete sign-in 14:11") || fw.out.shows("waiting for your delete sign-in") {
				t.Errorf("a view, once signed in, settled\n%s\nwith the block %q; want the sign-in's line, the block gone", fw.out.settledText(), fw.out.block)
			}
		}
		for _, fw := range []*following{one, two} {
			fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		}
		for _, ended := range []func() (flow.Ending, error){endOne, endTwo} {
			if _, err := ended(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// 5.5.8: a view that ends mid-sign-in stops its sign-in, asking the cloud
// no more, and leaves the run waiting for one: its detach says so.
func TestAViewClosedMidSignInStopsItsSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw, ended := signingInView(t, s)

		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		fw.press(terminal.Key{Rune: 'd'})
		end, err := ended()

		if end != flow.EndDetached || err != nil {
			t.Fatalf("Run() = %d, %v; want a detach", end, err)
		}
		if _, stopped := s.counts(); stopped != 1 {
			t.Errorf("the sign-in stopped %d times as its view closed, want once", stopped)
		}
		if got := fw.out.settledText(); !strings.Contains(got, "k7f2 waits for your delete sign-in · plan expires 15:02") || strings.Contains(got, "CODE-1") {
			t.Errorf("detached, the rows settled\n%s\nwant what the run waits for, and never the code", got)
		}
	})
}

// 4.4.10: r at the sign-in, typed once the sign-in could be seen, rejects
// the run: the question whose click it follows takes the reject, the
// view's sign-in stops, and its block goes. An r read before the sign-in
// was drawn rejects nothing.
func TestRAtTheSignInRejectsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw := newFollowing(signInAt)
		got := &answers{reply: recorded(seamtest.At(14, 11, 0))}
		fw.f.Answer, fw.f.SignIn = got.land, s.signIn
		fw.replay(seamtest.K7F2().Until(signInAt))
		ended := fw.run(t.Context())
		synctest.Wait()

		fw.press(typed('r', signInAt, -time.Second))
		if n := len(got.all()); n != 0 {
			t.Fatalf("an r read before the sign-in was drawn landed %d answers, want none", n)
		}
		fw.press(typed('r', signInAt, time.Second))

		if want := []answered{{seam.Question{Round: 1, Seq: 1}, flow.AnswerReject}}; !slices.Equal(got.all(), want) {
			t.Errorf("the answers landed = %+v, want %+v", got.all(), want)
		}
		if _, stopped := s.counts(); stopped != 1 || fw.out.shows("waiting for your delete sign-in") {
			t.Errorf("the sign-in stopped %d times, the block reading %q; want it stopped once, its block gone", stopped, fw.out.block)
		}
		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// A view whose sign-in won't stop, as one signing its token out can take
// a while, waits a few seconds for it at most: the view never freezes.
func TestAViewWaitsForItsSignInToStopAFewSecondsAtMost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(signInAt)
		release := make(chan struct{})
		fw.f.SignIn = func(context.Context, config.ProfileName, func(flow.DeviceSignIn)) error {
			<-release
			return nil
		}
		fw.replay(seamtest.K7F2().Until(signInAt))
		ended := fw.run(t.Context())
		synctest.Wait()
		began := time.Now()

		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		fw.press(terminal.Key{Rune: 'd'})
		end, err := ended()

		if took := time.Since(began); end != flow.EndDetached || err != nil || took > 5*time.Second {
			t.Errorf("Run() = %d, %v after %v; want a detach within a few seconds", end, err, took)
		}
		close(release)
		synctest.Wait()
	})
}

// A terminal with no room for a block shows the sign-in as rows: its link
// and code once they come, and how it came to nothing once it does.
func TestASignInWithNoBlockSettlesAsRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw := newFollowing(signInAt)
		fw.out.rowsAlone = true
		fw.f.SignIn = s.signIn
		fw.replay(seamtest.K7F2().Until(signInAt))
		ended := fw.run(t.Context())
		synctest.Wait()

		if got := fw.out.settledText(); strings.Count(got, "CODE-1") != 2 {
			t.Errorf("the rows settled\n%s\nwant the link and the code, once each", got)
		}
		s.ends <- &flow.SignInError{End: flow.SignInExpired}
		synctest.Wait()
		if got := fw.out.settledText(); strings.Count(got, "code expired 14:20") != 1 || strings.Count(got, "CODE-1") != 2 {
			t.Errorf("the rows settled\n%s\nwant the expiry once, the code no more", got)
		}
		fw.press(terminal.Key{Kind: terminal.KeyCtrlC})
		fw.press(terminal.Key{Rune: 'd'})
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// 5.5.3: a view that reads no keys starts no sign-in: it says what the run
// waits for, and ends.
func TestAViewReadingNoKeysStartsNoSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newSignIns()
		fw := newFollowing(signInAt)
		fw.f.View = flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
		fw.f.SignIn = s.signIn
		fw.replay(seamtest.K7F2().Until(signInAt))

		end, err := fw.run(t.Context())()

		if started, _ := s.counts(); end != flow.EndWaits || err != nil || started != 0 {
			t.Errorf("Run() = %d, %v, with %d sign-ins; want it to end waiting, none started", end, err, started)
		}
	})
}
