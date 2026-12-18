package flow_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/unit"
)

// answered is a question and the answer a key gave it.
type answered struct {
	q seam.Question
	a flow.Answer
}

// answers keeps the answers a follower lands, and is what reply says each
// recorded; with no reply, none records anything, and the run's own events
// say what did.
type answers struct {
	mu    sync.Mutex
	got   []answered
	reply func(seam.Question, flow.Answer) (*seam.Entry, error)
}

func (a *answers) land(_ context.Context, q seam.Question, ans flow.Answer) (*seam.Entry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.got = append(a.got, answered{q, ans})
	if a.reply == nil {
		return nil, nil
	}
	return a.reply(q, ans)
}

func (a *answers) all() []answered {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]answered(nil), a.got...)
}

// asked is a follower of run up to at, its question up, with the answers
// its keys land; askedAt is when the question was drawn.
func asked(t *testing.T, run seamtest.Run, at time.Time) (*following, *answers, func() (flow.Ending, error), context.CancelFunc) {
	t.Helper()
	fw := newFollowing(at)
	got := &answers{}
	fw.f.Answer = got.land
	fw.replay(run.Until(at))
	ctx, cancel := context.WithCancel(t.Context())
	ended := fw.run(ctx)
	synctest.Wait()
	return fw, got, ended, cancel
}

// typed is key r typed d after the moment the follower's clock reads.
func typed(r rune, at time.Time, d time.Duration) terminal.Key {
	return terminal.Key{Kind: terminal.KeyRune, Rune: r, At: at.Add(d)}
}

// 5.2.1, decision 38: one keypress answers the question; there's no
// default, so Enter answers nothing, nor does a key that isn't one of its
// own; and a key read before the question was drawn is thrown away.
func TestOneKeypressAnswersTheQuestion(t *testing.T) {
	at := seamtest.K7F2Asking
	tests := []struct {
		name string
		keys []terminal.Key
		want []answered
	}{
		{"a approves", []terminal.Key{typed('a', at, time.Second)}, []answered{{seam.Question{Round: 1, Seq: 1}, flow.AnswerApprove}}},
		{"r rejects", []terminal.Key{typed('r', at, time.Second)}, []answered{{seam.Question{Round: 1, Seq: 1}, flow.AnswerReject}}},
		{"Enter answers nothing", []terminal.Key{{Kind: terminal.KeyEnter, At: at.Add(time.Second)}}, nil},
		{"another key answers nothing", []terminal.Key{typed('y', at, time.Second), typed('q', at, time.Second)}, nil},
		{"a key typed before the question is thrown away", []terminal.Key{typed('a', at, -time.Millisecond)}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw, got, ended, cancel := asked(t, seamtest.K7F2(), at)
				if !fw.out.shows("3 resources will be destroyed. Apply 39 changes across 23 units?\n a approve, then your delete sign-in   r reject") {
					t.Fatalf("the block reads %q, want the question and its keys", fw.out.block)
				}
				for _, k := range tt.keys {
					fw.keys <- k
					synctest.Wait()
				}
				if g := got.all(); len(g) != len(tt.want) || len(g) > 0 && g[0] != tt.want[0] {
					t.Errorf("the keys landed %v, want %v", g, tt.want)
				}
				cancel()
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// Keys typed while the run is replayed, before its question is drawn, are
// thrown away, whenever they were read (5.2.1).
func TestKeysTypedBeforeTheQuestionIsDrawnAreThrownAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw := newFollowing(at)
		got := &answers{}
		fw.f.Answer = got.land
		for _, e := range seamtest.K7F2().Until(at) {
			fw.events <- flow.Event{Entry: e}
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		fw.keys <- typed('a', at, time.Hour)
		synctest.Wait()
		if g := got.all(); len(g) != 0 {
			t.Errorf("a key typed before the question was drawn landed %v, want nothing", g)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// 5.2.3: an approval given anywhere else, the approve command among them,
// answers the question in the view the same way, live: the keys go, the
// question settles with its answer beside it, and the wait for the sign-in
// follows.
func TestAnApprovalGivenElsewhereAnswersTheQuestionLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw, got, ended, cancel := asked(t, seamtest.K7F2(), at)
		defer cancel()
		fw.events <- flow.Event{Entry: seam.Entry{Time: seamtest.At(14, 10, 0), Event: seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaApprove,
		}}}
		synctest.Wait()
		if want := "3 resources will be destroyed. Apply 39 changes across 23 units?  approved 14:10 by you"; !strings.Contains(fw.out.settledText(), want) {
			t.Errorf("the rows settled end\n%s\nwant %q", fw.out.settledText(), want)
		}
		if fw.out.shows("a approve") || !fw.out.shows("waiting for your delete sign-in") {
			t.Errorf("the block reads %q, want the keys gone and the wait for the sign-in", fw.out.block)
		}
		if len(got.all()) != 0 {
			t.Errorf("the view landed %v of its own, want nothing", got.all())
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// decision 40, 70.3: Ctrl-C at the question, then d, leaves the run
// waiting: in the question's place, what the run waits for, and where to
// approve it.
func TestDetachingAtTheQuestionSaysWhatTheRunWaitsFor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2DetachedWaiting
		fw, _, ended, cancel := asked(t, seamtest.K7F2(), at)
		defer cancel()
		fw.keys <- terminal.Key{Kind: terminal.KeyCtrlC, At: at.Add(time.Second)}
		synctest.Wait()
		if !fw.out.shows("Detach from k7f2, or cancel it?") || !fw.out.shows("detach leaves it waiting; cancel ends it now") {
			t.Errorf("after Ctrl-C the block reads %q, want whether to detach or cancel", fw.out.block)
		}
		fw.keys <- terminal.Key{Kind: terminal.KeyRune, Rune: 'd', At: at.Add(2 * time.Second)}
		end, err := ended()
		if end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a detach", end, err)
		}
		if strings.Contains(fw.out.settledText(), "3 resources will be destroyed. Apply 39 changes across 23 units?") {
			t.Errorf("the rows settled end\n%s\nwant the question gone, what the run waits for in its place", fw.out.settledText())
		}
		for _, want := range []string{"k7f2 waits for your approval, then your delete sign-in · plan expires 15:02", "you stopped watching at 14:05", "terrace watch k7f2"} {
			if !strings.Contains(fw.out.settledText(), want) {
				t.Errorf("the rows settled end\n%s\nwant %q", fw.out.settledText(), want)
			}
		}
	})
}

// 4.7.2, 4.7.7: a plan's offer is a and q; q ends the command, the offer
// left standing.
func TestQLeavesAPlansOfferStanding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw, got, ended, cancel := asked(t, seamtest.K7F2Offer(), at)
		defer cancel()
		if !fw.out.shows("3 resources will be destroyed. Apply 39 changes across 23 units?\n a apply, then your delete sign-in   q not now") {
			t.Fatalf("the block reads %q, want the offer and its keys", fw.out.block)
		}
		fw.keys <- typed('r', at, time.Second)
		synctest.Wait()
		fw.keys <- typed('q', at, time.Second)
		end, err := ended()
		if end != flow.EndLeft || err != nil {
			t.Errorf("Run() = %d, %v; want the offer left", end, err)
		}
		if len(got.all()) != 0 {
			t.Errorf("the offer's keys landed %v, want nothing: r isn't its key", got.all())
		}
		if !strings.Contains(fw.out.settledText(), "k7f2's plan can still be applied until 15:02") {
			t.Errorf("the rows settled end\n%s\nwant the offer standing", fw.out.settledText())
		}
	})
}

// 5.1.6, 5.S18: a question whose delete sign-in wasn't set up as the run
// started says so, and how to set it up and plan again, offers no approve
// key, and a answers nothing; it can still be rejected.
func TestAQuestionWhoseSignInIsntSetUpCantBeApproved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.R6D9Asking
		fw, got, ended, cancel := asked(t, seamtest.R6D9().SignInMissing(), at)
		defer cancel()
		if fw.out.shows("a approve") || !fw.out.shows("can't be approved: its delete sign-in wasn't set up when it started") || !fw.out.shows("terrace accounts") || !fw.out.shows("r reject") {
			t.Errorf("the block reads %q, want the sign-in not set up as it started, how to set it up, and no approve key", fw.out.block)
		}
		fw.keys <- typed('a', at, time.Second)
		synctest.Wait()
		fw.keys <- typed('r', at, time.Second)
		synctest.Wait()
		if g := got.all(); len(g) != 1 || g[0].a != flow.AnswerReject {
			t.Errorf("the keys landed %v, want the reject alone", g)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// 4.2.5: a plan's offer stands only until it's taken: a later round's
// question, once it is, is an approval, as an apply's is, which r rejects.
func TestALaterRoundOfAnOfferTakenIsAnApproval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := k7f2Round2
		fw, got, ended, cancel := asked(t, seamtest.K7F2().AsPlan(), at)
		defer cancel()
		if !fw.out.shows("Nothing will be destroyed. Apply 2 changes to data/etl?   a approve   r reject") || fw.out.shows("q not now") || fw.out.shows("details") {
			t.Errorf("the block reads %q, want round 2's approval, with its reject", fw.out.block)
		}
		fw.keys <- typed('r', at, time.Second)
		synctest.Wait()
		if g := got.all(); len(g) != 1 || g[0].a != flow.AnswerReject {
			t.Errorf("the keys landed %v, want the reject", g)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// A terminal with no room for a block prints the question once with its
// keys, and its answer settles below them (design/terminal-ui.md, "Narrow,
// short or dumb terminals").
func TestWithNoRoomTheQuestionPrintsOnceAndIsAnsweredBelow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		at := seamtest.K7F2Asking
		fw := newFollowing(at)
		fw.resize(108, 9)
		got := &answers{}
		fw.f.Answer = got.land
		fw.replay(seamtest.K7F2().Until(at))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		time.Sleep(3 * flow.SpinnerFrame)
		synctest.Wait()
		if n := strings.Count(fw.out.settledText(), "3 resources will be destroyed. Apply 39 changes across 23 units?"); n != 1 {
			t.Errorf("the question settled %d times, want once", n)
		}
		fw.keys <- typed('a', at, time.Second)
		synctest.Wait()
		if g := got.all(); len(g) != 1 || g[0].a != flow.AnswerApprove {
			t.Errorf("the keys landed %v, want the approval", g)
		}
		fw.events <- flow.Event{Entry: seam.Entry{Time: seamtest.At(14, 10, 0), Event: seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal,
		}}}
		synctest.Wait()
		settled := fw.out.settled
		if last := lastNonBlank(settled); last != " approved 14:10 by you" {
			t.Errorf("the rows settled end on %q, want the answer alone below the keys", last)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

func lastNonBlank(rows []string) string {
	for _, row := range slices.Backward(rows) {
		if strings.TrimSpace(row) != "" {
			return row
		}
	}
	return ""
}

// Short of room, a key line's hints go from the right, in their order, but
// for the last, which always stays (design/terminal-ui.md, "Keys"); at the
// flow's least width every question's keys fit whole.
func TestTheHintsDropInTheirOrder(t *testing.T) {
	t.Parallel()
	keys := [][2]string{{"s", "sign in again"}, {"r", "reject"}, {"ctrl-c", "detach"}}
	tests := []struct {
		width int
		want  string
	}{
		{flow.LeastWidth, " s sign in again   r reject   ctrl-c detach"},
		{40, " s sign in again   ctrl-c detach"},
		{30, " ctrl-c detach"},
	}
	for _, tt := range tests {
		if got := flow.KeyLineText(tt.width, keys...); got != tt.want {
			t.Errorf("at %d the key line reads %q, want %q", tt.width, got, tt.want)
		}
	}
}

// added is a round's changes in u: one resource added.
func added(u unit.Path) seam.UnitChanges {
	return seam.UnitChanges{Unit: u, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "terraform_data.x"}}}
}

// Whenever the view asks, its block is the question: one that follows a
// summary with nothing to print, the round's rows still live, shows in
// their place, so a is never answered unseen.
func TestTheBlockIsTheQuestionWheneverItAsks(t *testing.T) {
	t.Parallel()
	at := seamtest.At(14, 0, 0)
	run := seamtest.K7F2Started()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, ev := range []seam.Event{
		run,
		seam.UnitStarted{Unit: run.Units[0].Path, Phase: seam.PhasePlan, Round: 1},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: at, ExpiresAt: at.Add(time.Hour), Needs: seam.NeedClick,
			Units:   []seam.UnitChanges{added(run.Units[1].Path), added(run.Units[2].Path)},
			Applies: []unit.Path{run.Units[1].Path, run.Units[2].Path}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: at.Add(time.Hour)},
	} {
		v.Settle(seam.Entry{Time: at, Event: ev}, flow.MostWidth)
	}
	if !v.Asking() {
		t.Fatal("the view isn't asking")
	}
	got := blockText(v, at)
	if !strings.Contains(got, "a approve") || strings.Contains(got, "platform/vpc") {
		t.Errorf("asking, the block reads\n%s\nwant the question and its keys alone", got)
	}
}
