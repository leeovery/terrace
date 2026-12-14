package flow_test

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terminal"
)

// recorded is a reply that records each answer as the record would: at
// at, by the person, from the terminal.
func recorded(at time.Time) func(seam.Question, flow.Answer) (*seam.Entry, error) {
	return func(q seam.Question, a flow.Answer) (*seam.Entry, error) {
		answer := seam.AnswerApproved
		if a == flow.AnswerReject {
			answer = seam.AnswerRejected
		}
		return &seam.Entry{Time: at, Event: seam.Answered{Question: q, Answer: answer, By: seam.ByYou, Via: seam.ViaTerminal}}, nil
	}
}

// k7f2Round2 is when k7f2's round 2 asks its question.
var k7f2Round2 = seamtest.At(14, 24, 52)

// 5.4.1: approve on a run whose question waits at a later round opens at
// that round's plan, under the run's title: the earlier rounds'
// approvals, replayed, end nothing. Its keys answer that round's question,
// and once it's approved, approve ends on how to watch the apply.
func TestApproveOpensAtTheRoundWhoseQuestionWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := k7f2Round2
		fw := newFollowing(at)
		fw.f.View = flow.NewView(flow.Options{Zone: seamtest.Zone, From: 2, Approving: true})
		got := &answers{reply: recorded(seamtest.At(14, 25, 0))}
		fw.f.Answer = got.land
		fw.replay(seamtest.K7F2().Until(at))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		settled := fw.out.settledText()
		if !strings.HasPrefix(strings.TrimSpace(settled), "terrace  apply acme-prod/production") ||
			!strings.Contains(settled, "round 2 of 2 · under eu-west-1 · planned 14:24") || strings.Contains(settled, "round 1 of 2") {
			t.Errorf("approve at round 2 settled\n%s\nwant it opened at round 2's plan, under the run's title", settled)
		}
		if !fw.out.shows("Nothing will be destroyed. Apply 2 changes to data/etl?") {
			t.Fatalf("the block reads %q, want round 2's question", fw.out.block)
		}
		fw.keys <- typed('a', at, time.Second)
		end, err := ended()
		if want := (answered{seam.Question{Round: 2, Seq: 2}, flow.AnswerApprove}); len(got.all()) != 1 || got.all()[0] != want {
			t.Errorf("a landed %v, want %v", got.all(), want)
		}
		if end != flow.EndApproved || err != nil {
			t.Errorf("Run() = %d, %v; want it ended on the approval", end, err)
		}
		if !strings.Contains(fw.out.settledText(), "watch the apply") {
			t.Errorf("approve ended\n%s\nwant next, watch the apply", fw.out.settledText())
		}
	})
}

// decision 38: keys read in one burst with others, as a paste the terminal
// doesn't bracket arrives, answer nothing: not the approval question, not
// the offer, not Ctrl-C's question.
func TestABurstAnswersNothing(t *testing.T) {
	at := seamtest.K7F2Asking
	burst := func(r rune) terminal.Key {
		k := typed(r, at, time.Second)
		k.Burst = true
		return k
	}
	ctrlC := terminal.Key{Kind: terminal.KeyCtrlC, At: at.Add(time.Second)}
	tests := []struct {
		name string
		run  seamtest.Run
		keys []terminal.Key
	}{
		{"the approval question", seamtest.K7F2(), []terminal.Key{burst('a'), burst('r')}},
		{"the offer", seamtest.K7F2Offer(), []terminal.Key{burst('a'), burst('q')}},
		{"Ctrl-C's question", seamtest.K7F2(), []terminal.Key{ctrlC, burst('d'), burst('c')}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw, got, ended, cancel := asked(t, tt.run, at)
				for _, k := range tt.keys {
					fw.keys <- k
					synctest.Wait()
				}
				if len(got.all()) != 0 || fw.cancels.Load() != 0 {
					t.Errorf("a burst landed %v and %d cancels, want nothing", got.all(), fw.cancels.Load())
				}
				cancel()
				if end, err := ended(); end != flow.EndDetached || err != nil {
					t.Errorf("Run() = %d, %v; want the view still up until the test ended it", end, err)
				}
			})
		})
	}
}

// decision 38: the keys typed before a question can be seen are thrown
// away, read or not: the terminal's keys are fenced as the question is
// first drawn, not on each redraw, and again as it's drawn from nothing
// once the process is continued after Ctrl-Z, and a key typed before then
// answers nothing. So for the sign-in, whose r rejects.
func TestTheKeysAreFencedAsTheQuestionIsDrawn(t *testing.T) {
	tests := []struct {
		name   string
		at     time.Time
		signIn bool
	}{
		{"the question", seamtest.K7F2Asking, false},
		{"the sign-in", signInAt, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(tt.at)
				var now atomic.Pointer[time.Time]
				now.Store(&tt.at)
				fw.f.Now = func() time.Time { return *now.Load() }
				var flushes atomic.Int32
				stops := make(chan os.Signal)
				fw.f.Keyboard.Fence = func() error { flushes.Add(1); return nil }
				fw.f.Keyboard.Stops = stops
				fw.f.Keyboard.Suspend = func() error { return nil }
				got := &answers{reply: recorded(tt.at.Add(2 * time.Minute))}
				fw.f.Answer = got.land
				if tt.signIn {
					fw.f.SignIn = newSignIns().signIn
				}
				fw.replay(seamtest.K7F2().Until(tt.at))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ended := fw.run(ctx)
				synctest.Wait()
				time.Sleep(5 * flow.SpinnerFrame)
				synctest.Wait()
				if n := flushes.Load(); n != 1 {
					t.Errorf("drawn and redrawn, %s fenced the keys %d times, want once", tt.name, n)
				}

				continued := tt.at.Add(time.Minute)
				now.Store(&continued)
				stops <- syscall.SIGTSTP
				synctest.Wait()
				if n := flushes.Load(); n != 2 {
					t.Errorf("continued after Ctrl-Z, the keys were fenced %d times in all, want twice", n)
				}
				fw.press(typed('r', tt.at, 30*time.Second))
				if n := len(got.all()); n != 0 {
					t.Errorf("an r typed before the process was continued landed %d answers, want none", n)
				}
				cancel()
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// decision 38: brought back to the foreground, after it was continued in
// the background, the view draws its question from nothing as after a
// Ctrl-Z: the keys fenced again, and a key typed before then answers
// nothing.
func TestTheKeysAreFencedAgainOnceTheViewIsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw := newFollowing(at)
		var now atomic.Pointer[time.Time]
		now.Store(&at)
		fw.f.Now = func() time.Time { return *now.Load() }
		var flushes atomic.Int32
		var back atomic.Bool
		fw.f.Keyboard.Fence = func() error { flushes.Add(1); return nil }
		fw.f.Keyboard.Back = func() (bool, error) { return back.Swap(false), nil }
		got := &answers{reply: recorded(at.Add(2 * time.Minute))}
		fw.f.Answer = got.land
		fw.replay(seamtest.K7F2().Until(at))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		time.Sleep(5 * flow.SpinnerFrame)
		synctest.Wait()

		continued := at.Add(time.Minute)
		now.Store(&continued)
		back.Store(true)
		time.Sleep(flow.SpinnerFrame)
		synctest.Wait()
		if n := flushes.Load(); n != 2 {
			t.Errorf("brought back, the keys were fenced %d times in all, want twice", n)
		}
		fw.press(typed('r', at, 30*time.Second))
		if n := len(got.all()); n != 0 {
			t.Errorf("an r typed before the view was back landed %d answers, want none", n)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Once an answer lands here, the question takes no other key, and what
// settles is what the record took: a, then q, at a plan's offer takes the
// offer, and the view never says it stands; detached at the sign-in that
// follows, it says the run waits for the sign-in.
func TestAnAnswerLandedTakesNoOtherKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw := newFollowing(at)
		got := &answers{reply: recorded(at.Add(time.Second))}
		fw.f.Answer = got.land
		fw.replay(seamtest.K7F2Offer().Until(at))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		for _, r := range []rune{'a', 'q', 'a'} {
			fw.keys <- typed(r, at, time.Second)
			synctest.Wait()
		}
		if len(got.all()) != 1 {
			t.Errorf("a, q, a landed %v, want the first a alone", got.all())
		}
		if !strings.Contains(fw.out.settledText(), "3 resources will be destroyed. Apply 39 changes across 23 units?  approved 14:09 by you") || !fw.out.shows("waiting for your delete sign-in") {
			t.Errorf("the rows settled end\n%s\nthe block %q; want the offer taken, then the wait for the sign-in", fw.out.settledText(), fw.out.block)
		}
		fw.keys <- terminal.Key{Kind: terminal.KeyCtrlC, At: at.Add(2 * time.Second)}
		synctest.Wait()
		fw.keys <- typed('d', at, 3*time.Second)
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a detach", end, err)
		}
		settled := fw.out.settledText()
		if strings.Contains(settled, "can still be applied until") || !strings.Contains(settled, "k7f2 waits for your delete sign-in") {
			t.Errorf("detached, the rows settled end\n%s\nwant the run waiting for the sign-in, never the offer standing", settled)
		}
	})
}

// 4.2.5: taking a plan's offer while another run holds its units leaves
// the offer up, saying which run holds them and to try again once it's
// done. The view goes on, and a takes it again.
func TestAnOfferHeldByAnotherRunStaysUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw := newFollowing(at)
		got := &answers{reply: func(seam.Question, flow.Answer) (*seam.Entry, error) {
			return nil, &flow.HeldError{By: "w3k1"}
		}}
		fw.f.Answer = got.land
		fw.replay(seamtest.K7F2Offer().Until(at))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		fw.keys <- typed('a', at, time.Second)
		synctest.Wait()
		if !fw.out.shows("run w3k1 is using some of these units: press a again once it's finished") || !fw.out.shows("a apply, then your delete sign-in   q not now") {
			t.Errorf("the block reads %q, want the offer up, saying w3k1 holds its units", fw.out.block)
		}
		fw.keys <- typed('a', at, 2*time.Second)
		synctest.Wait()
		if len(got.all()) != 2 {
			t.Errorf("a, again, landed %v, want both tried", got.all())
		}
		cancel()
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want the view still up until the test ended it", end, err)
		}
	})
}

// 7.2.1, 9.3.1: a note the agent attaches before the round's plan prints
// with it, after its units and before the question, in the run's view and
// in approve's.
func TestANoteAttachedBeforeTheSummaryPrintsInIt(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2()
	var note seam.Entry
	var rest []seam.Entry
	for _, e := range run.Entries {
		if _, ok := e.Event.(seam.NoteAttached); ok {
			note = e
			continue
		}
		rest = append(rest, e)
	}
	note.Time = rest[0].Time.Add(time.Second)
	entries := append([]seam.Entry{rest[0], note}, rest[1:]...)
	for _, opt := range []flow.Options{{}, {From: 1, Approving: true}} {
		var out bytes.Buffer
		lines := flow.NewLines(&out, ink.None)
		opt.Zone, opt.KeysUnread = seamtest.Zone, true
		view := flow.NewView(opt)
		for _, e := range entries {
			if e.Time.After(seamtest.K7F2Asking) {
				break
			}
			if err := lines.Draw(view.Settle(e, flow.MostWidth), nil); err != nil {
				t.Fatal(err)
			}
		}
		text := out.String()
		units, note := strings.Index(text, "– no changes  platform/vpc"), strings.Index(text, "the agent's note  14:00")
		if note < 0 || note < units || strings.Count(text, "the agent's note") != 1 {
			t.Errorf("from round %d, the note attached at 14:00 is at %d, the summary's units end at %d:\n%s\nwant it once, after the units", opt.From, note, units, text)
		}
	}
}

// 7.2.1: a note held for a summary that never comes still prints, once:
// where the plan ends with none, as the run closes or the apply starts;
// and a run that applies with no approval has no summary to hold its
// notes for, so they print where they land.
func TestANoteHeldForASummaryThatNeverComesStillPrints(t *testing.T) {
	t.Parallel()
	const said = "the agent's word"
	note := func(at time.Time) seam.Entry { return seam.Entry{Time: at, Event: seam.NoteAttached{Text: said}} }
	planning := seamtest.K7F2Planning
	p2g7 := seamtest.P2G7().Entries
	begun := p2g7[0].Time
	waits := []seam.UnitWait{{Unit: p2g7[0].Event.(seam.RunStarted).Units[6].Path, Reason: seam.WaitReasonMockOutputs}}
	tests := []struct {
		name    string
		entries []seam.Entry
		before  string
	}{
		{"a plan failing before its summary", slices.Concat(seamtest.K7F2().Until(planning), []seam.Entry{
			note(planning), {Time: planning.Add(time.Second), Event: seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1}},
		}), "✗ failed 14:01"},
		{"an apply with no approval", slices.Concat(p2g7[:2], []seam.Entry{note(begun.Add(time.Second))}), ""},
		{"a round planned with no summary, then applied", slices.Concat(p2g7[:2], []seam.Entry{
			{Time: begun.Add(time.Minute), Event: seam.RoundFinished{Round: 1, Waiting: waits}},
			note(begun.Add(61 * time.Second)),
			{Time: begun.Add(62 * time.Second), Event: seam.ApplyStarted{Round: 2}},
		}), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			lines := flow.NewLines(&out, ink.None)
			view := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
			for _, e := range tt.entries {
				if err := lines.Draw(view.Settle(e, flow.MostWidth), nil); err != nil {
					t.Fatal(err)
				}
			}
			text := out.String()
			at := strings.Index(text, said)
			if strings.Count(text, said) != 1 || tt.before != "" && at > strings.Index(text, tt.before) {
				t.Errorf("the note prints at %d in\n%s\nwant it once, before %q", at, text, tt.before)
			}
		})
	}
}

// 4.4.11: a plan's offer taken is an apply: detached as it applies, the
// view sends the person to watch the apply.
func TestDetachingFromAnOfferTakenFollowsTheApply(t *testing.T) {
	t.Parallel()
	at := seamtest.K7F2Asking
	entries := append(seamtest.K7F2Offer().Until(at),
		seam.Entry{Time: at.Add(time.Second), Event: seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal,
		}},
		seam.Entry{Time: at.Add(2 * time.Second), Event: seam.SignedIn{User: "acme-prod-delete"}},
		seam.Entry{Time: at.Add(3 * time.Second), Event: seam.ApplyStarted{Round: 1}})
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, e := range entries {
		v.Settle(e, flow.MostWidth)
	}
	var text []string
	for _, r := range v.Detach(at.Add(4*time.Second), flow.MostWidth) {
		text = append(text, r.Text())
	}
	if got := strings.Join(text, "\n"); !strings.Contains(got, "watch the apply") {
		t.Errorf("detached from the offer's apply, the rows read\n%s\nwant next, watch the apply", got)
	}
}

// An answer that records nothing here, as where the question went before
// it landed, still takes the question's keys: no other answers it, and q
// leaves nothing standing, until the run's own events say what happened.
func TestAQuestionAnsweredHereTakesNoMoreKeys(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw, got, ended, cancel := asked(t, seamtest.K7F2Offer(), at)
		for _, r := range []rune{'a', 'a', 'q'} {
			fw.keys <- typed(r, at, time.Second)
			synctest.Wait()
		}
		if len(got.all()) != 1 {
			t.Errorf("a, a, q landed %v, want the first a alone", got.all())
		}
		cancel()
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want the view still up until the test ended it, q taking nothing", end, err)
		}
	})
}

// A round's plan settles as its summary comes, before the question that
// follows it is put: its line says when it was planned and expires, and
// OpenTofu's text of it follows.
func TestARoundsPlanSettlesAsItsSummaryComes(t *testing.T) {
	run := seamtest.K7F2()
	var out bytes.Buffer
	lines := flow.NewLines(&out, ink.None)
	view := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	for _, e := range run.Entries {
		if err := lines.Draw(view.Settle(e, flow.MostWidth), nil); err != nil {
			t.Fatal(err)
		}
		if _, ok := e.Event.(seam.Summary); ok {
			break
		}
	}

	text := out.String()
	for _, want := range []string{"planned 14:02 · expires 15:02", "Plan: 2 to add, 2 to change, 1 to destroy."} {
		if !strings.Contains(text, want) {
			t.Errorf("settled up to the summary\n%s\nwant %q", text, want)
		}
	}
}
