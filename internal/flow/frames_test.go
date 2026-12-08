package flow_test

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// framesDir holds the golden frames, drawn by the build: `go test
// ./internal/flow -run Frames -update` writes them again from what the
// tests draw.
const framesDir = "testdata/frames"

// tall is a terminal tall enough that nothing a frame draws scrolls away.
const tall = 400

// nordfox is the frames' look: 24-bit, on a dark terminal.
var nordfox = ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeDark}

// drawing is a run driven through a view and a live region on a virtual
// terminal: each event settles as it comes, the block redrawn after it at
// that moment.
type drawing struct {
	t      *testing.T
	view   *flow.View
	region *flow.Region
	term   *frametest.Terminal
	screen flow.Screen
	// now is the view's clock, and shown when each event is drawn in the
	// frames.
	now   time.Time
	shown func(seam.Entry) time.Time
}

func draw(t *testing.T, width, height int, pal ink.Palette) *drawing {
	t.Helper()
	return drawWith(t, width, height, pal, flow.Options{})
}

// drawWith is draw with the view worded with opt.
func drawWith(t *testing.T, width, height int, pal ink.Palette, opt flow.Options) *drawing {
	t.Helper()
	term := frametest.NewTerminal(width, height)
	d := &drawing{
		t: t, region: flow.NewRegion(term, pal, fixed(width)), term: term,
		screen: flow.Screen{Width: width, Height: height},
		shown:  func(e seam.Entry) time.Time { return e.Time },
	}
	opt.Zone, opt.Now = seamtest.Zone, func() time.Time { return d.now }
	d.view = flow.NewView(opt)
	return d
}

// of draws run's events at the moments its frames draw them.
func (d *drawing) of(run seamtest.Run) *drawing {
	d.shown = run.ShownAt
	return d
}

// play settles each of entries in turn, as watch replays a run it joins:
// every row settled so far, then, once caught up, the block.
func (d *drawing) play(entries []seam.Entry) *drawing {
	d.t.Helper()
	for _, e := range entries {
		d.now = d.shown(e)
		d.must(d.region.Draw(d.view.Settle(e, d.screen.Width), nil))
	}
	return d
}

// withCursor is the terminal's text and cells to the row its cursor waits
// on, under a question's keys: the frames of a question draw that row.
func (d *drawing) withCursor(frame string) string {
	d.t.Helper()
	if row, _ := d.term.Cursor(); row != len(d.term.Grid()) {
		d.t.Fatalf("the cursor waits on row %d, want the one under the last drawn, %d", row, len(d.term.Grid()))
	}
	return frame + "\n"
}

// at draws the block as it stands at now.
func (d *drawing) at(now time.Time) *drawing {
	d.t.Helper()
	d.must(d.region.Draw(nil, d.view.Block(d.screen, flow.Tick{Now: now})))
	return d
}

func (d *drawing) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatalf("drawing: %v", err)
	}
	if err := d.term.Err(); err != nil {
		d.t.Fatalf("the terminal was written what it can't apply: %v", err)
	}
}

// fromTitle is the terminal's text and cells from the run's title, which
// prints once: the run as the view drew it, less what printed before it.
func (d *drawing) fromTitle() string {
	d.t.Helper()
	g := d.term.Grid()
	from := 0
	for i, text := range g.Text() {
		if strings.HasPrefix(text, " terrace  ") {
			from = i
			break
		}
	}
	return g[from:].ANSI()
}

// disagreeing are the frames known to disagree with what draws them: each
// a finding reported, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{}

// TestRunFramesDrawAsTheirGoldenFrames holds whole runs, driven by fixed
// events through a view and a live region on a virtual terminal at each
// frame's width, to their golden frames, cell for cell.
func TestRunFramesDrawAsTheirGoldenFrames(t *testing.T) {
	t.Parallel()
	drawn := map[string]string{}
	k7f2, failed, p2g7 := seamtest.K7F2(), seamtest.K7F2Failure(), seamtest.P2G7()
	for _, w := range []int{52, 73, 108, 138} {
		name := func(stem string) string { return stem + "-" + itoa(w) }
		drawn[name("plan")] = draw(t, w, tall, nordfox).
			play(k7f2.Until(seamtest.K7F2Planning)).at(seamtest.K7F2Planning).term.ANSI()
		drawn[name("apply")] = draw(t, w, tall, nordfox).of(k7f2).
			play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).fromTitle()
		drawn[name("failure")] = draw(t, w, tall, nordfox).of(failed).play(failed.Entries).fromTitle()
		drawn[name("idle")] = idleAt(t, w, tall).ANSI()
		drawn[name("question")] = asking(t, w, nordfox, k7f2, seamtest.K7F2Asking)
		drawn[name("question-click")] = asking(t, w, nordfox, seamtest.H3W8(), seamtest.H3W8Asking)
		drawn[name("done")] = draw(t, w, tall, nordfox).of(k7f2).play(k7f2.Entries).fromTitle()
		drawn[name("signin")] = signingInAt(t, w, tall, k7f2, nil).fromTitle()
		if w == 138 {
			continue
		}
		drawn[name("signin-expired")] = signingInAt(t, w, tall, k7f2, &flow.SignInError{End: flow.SignInExpired}).fromTitle()
		drawn[name("signin-done")] = draw(t, w, tall, nordfox).of(k7f2).play(throughFirst[seam.SignedIn](k7f2)).fromTitle()
		for stem, run := range map[string]seamtest.Run{
			"expired": seamtest.H3W8(), "rejected": seamtest.K7F2Rejected(), "one-round": seamtest.U3K9(),
			"plan-withdrawn": seamtest.K7F2Withdrawn(), "plan-none": seamtest.B6M3(),
		} {
			drawn[name(stem)] = draw(t, w, tall, nordfox).of(run).play(run.Entries).fromTitle()
		}
		drawn[name("plan-offer")] = asking(t, w, nordfox, seamtest.K7F2Offer(), seamtest.K7F2Asking)
		drawn[name("destroy")] = asking(t, w, nordfox, seamtest.R6D9(), seamtest.R6D9Asking)
		drawn[name("run")] = draw(t, w, tall, nordfox).of(k7f2).play(k7f2.Entries).term.ANSI()
		drawn[name("cancelled")] = cancelledAt(t, w, tall).fromTitle()
		drawn[name("detached-waiting")] = detachedWaitingAt(t, w, tall, k7f2).fromTitle()
		drawn[name("approve")] = approvedAt(t, w, tall).term.ANSI()
		drawn[name("apply-free")] = draw(t, w, tall, nordfox).
			play(p2g7.Until(seamtest.P2G7Applying)).at(seamtest.P2G7Applying).term.ANSI()
		drawn[name("round2-plan")] = draw(t, w, tall, nordfox).
			play(k7f2.Until(seamtest.K7F2Round2Planning)).at(seamtest.K7F2Round2Planning).fromTitle()
		ctrlc := draw(t, w, tall, nordfox).play(k7f2.Until(seamtest.K7F2Applying))
		ctrlc.view.PutQuestion()
		drawn[name("ctrlc")] = ctrlc.at(seamtest.K7F2Applying).fromTitle()
		drawn[name("detached")] = detachedAt(t, w, tall, k7f2).fromTitle()
		drawn[name("watch-join")] = draw(t, w, tall, nordfox).of(k7f2).
			play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).term.ANSI()
	}
	dayfox := ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeLight}
	drawn["apply-108-dayfox"] = draw(t, 108, tall, dayfox).
		play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).fromTitle()
	drawn["question-108-dayfox"] = asking(t, 108, dayfox, k7f2, seamtest.K7F2Asking)
	for _, size := range [][2]int{{138, 15}, {73, 11}, {73, 10}, {52, 14}, {52, 10}} {
		d := draw(t, size[0], size[1], nordfox).play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying)
		drawn["short-"+itoa(size[0])+"x"+itoa(size[1])] = d.term.ScreenANSI()
	}
	for _, size := range [][2]int{{73, 12}, {52, 10}} {
		d := draw(t, size[0], size[1], nordfox).play(k7f2.Until(seamtest.K7F2Planning)).at(seamtest.K7F2Planning)
		drawn["short-plan-"+itoa(size[0])+"x"+itoa(size[1])] = d.term.ScreenANSI()
	}
	frametest.Check(t, framesDir, drawn, disagreeing)
}

// asking is run's plan and its question as they stand at at, on a
// terminal w wide: from the run's title to the row the cursor waits on,
// after the question's keys.
func asking(t *testing.T, w int, pal ink.Palette, run seamtest.Run, at time.Time) string {
	t.Helper()
	d := draw(t, w, tall, pal).of(run).play(run.Until(at)).at(at)
	return d.withCursor(d.fromTitle())
}

// k7f2SignIn is k7f2's delete sign-in as its view's cloud gives it.
var k7f2SignIn = flow.DeviceSignIn{
	Link:     "https://device.sso.eu-west-1.amazonaws.com/?user_code=QRVM-XKTB",
	BaseLink: "https://device.sso.eu-west-1.amazonaws.com/",
	Code:     "QRVM-XKTB", ExpiresAt: seamtest.At(14, 20, 0),
}

// signingInAt is k7f2 clicked at 14:10, its view's sign-in showing its
// link and code, at 14:10:20, on a terminal w by h; or where ended is set,
// that sign-in come to nothing as ended says once its code expired, at
// 14:20:30.
func signingInAt(t *testing.T, w, h int, k7f2 seamtest.Run, ended error) *drawing {
	t.Helper()
	at := seamtest.At(14, 10, 20)
	d := draw(t, w, h, nordfox).of(k7f2).play(k7f2.Until(at))
	try := d.view.StartSignIn()
	d.view.SignInShown(try, k7f2SignIn)
	if ended != nil {
		at = seamtest.At(14, 20, 30)
		d.view.SignInEnded(try, ended, seamtest.At(14, 20, 0))
	}
	return d.at(at)
}

// throughFirst is run's events up to and including its first of type E.
func throughFirst[E seam.Event](run seamtest.Run) []seam.Entry {
	for i, e := range run.Entries {
		if _, ok := e.Event.(E); ok {
			return run.Entries[:i+1]
		}
	}
	return run.Entries
}

// cancelledAt is k7f2 cancelled with c at Ctrl-C's question, 6m 41s into
// its apply, on a terminal w by h: the question answered, the running
// units finishing, and the close.
func cancelledAt(t *testing.T, w, h int) *drawing {
	t.Helper()
	run := seamtest.K7F2Cancelled()
	d := draw(t, w, h, nordfox).of(run).play(run.Until(seamtest.K7F2Applying))
	d.view.PutQuestion()
	d.at(seamtest.K7F2Applying)
	d.view.CancelAsked()
	return d.play(run.After(seamtest.K7F2Applying))
}

// detachedWaitingAt is k7f2 detached with d at Ctrl-C's question, put at
// its approval question, on a terminal w by h.
func detachedWaitingAt(t *testing.T, w, h int, k7f2 seamtest.Run) *drawing {
	t.Helper()
	at := seamtest.K7F2DetachedWaiting
	d := draw(t, w, h, nordfox).of(k7f2).play(k7f2.Until(at)).at(at)
	d.view.PutQuestion()
	d.at(at)
	d.must(d.region.Draw(d.view.Detach(at, w), nil))
	d.must(d.region.Close())
	return d
}

// approvedAt is terrace approve u3k9, run by Lee in a terminal w by h: the
// round's plan under the run's title, the question, and once approved, how
// to follow it.
func approvedAt(t *testing.T, w, h int) *drawing {
	t.Helper()
	run := seamtest.U3K9()
	d := drawWith(t, w, h, nordfox, flow.Options{From: 1, Approving: true}).of(run).
		play(run.Until(seamtest.U3K9Asking)).at(seamtest.U3K9Asking)
	for _, e := range run.After(seamtest.U3K9Asking) {
		if d.view.Finished() {
			break
		}
		d.play([]seam.Entry{e})
	}
	d.must(d.region.Close())
	return d
}

// detachedAt is k7f2 detached 6m into its apply, on a terminal w by h:
// the block clears to a line saying the run goes on, then where to follow
// it.
func detachedAt(t *testing.T, w, h int, k7f2 seamtest.Run) *drawing {
	t.Helper()
	d := draw(t, w, h, nordfox).play(k7f2.Until(seamtest.K7F2Detached)).at(seamtest.K7F2Detached)
	d.must(d.region.Draw(d.view.Detach(seamtest.K7F2Detached, w), nil))
	d.must(d.region.Close())
	if d.term.CursorHidden() {
		t.Error("the cursor is hidden once detached, want it shown")
	}
	return d
}

// idleAt is watch with nothing running at 14:31, 4m 12s into its wait, on
// a terminal w by h.
func idleAt(t *testing.T, w, h int) *frametest.Terminal {
	t.Helper()
	term := frametest.NewTerminal(w, h)
	region := flow.NewRegion(term, nordfox, fixed(w))
	view := flow.Idle{
		Repo: "~/infra", Since: seamtest.At(14, 26, 48), Zone: seamtest.Zone,
		Last: &flow.LastRun{Code: "k7f2", Verb: "apply", Target: "acme-prod/production", State: seam.StateDone, At: seamtest.At(14, 26, 2), Applies: true},
	}
	screen := flow.Screen{Width: w, Height: h}
	if err := region.Draw(view.Header(w), view.Block(screen, flow.Tick{Now: seamtest.At(14, 31, 0)})); err != nil {
		t.Fatal(err)
	}
	if err := term.Err(); err != nil {
		t.Fatal(err)
	}
	return term
}

func itoa(n int) string { return strconv.Itoa(n) }

// fixed is a terminal width that never changes.
func fixed(cols int) func() int { return func() int { return cols } }
