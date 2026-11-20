package flow_test

import (
	"slices"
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

// framesDir holds the golden frames, copied from design/paper/round3's
// frames: `go test ./internal/flow -run Frames -update` writes them again
// from what the tests draw.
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
}

func draw(t *testing.T, width, height int, pal ink.Palette) *drawing {
	t.Helper()
	term := frametest.NewTerminal(width, height)
	return &drawing{
		t: t, view: flow.NewView(flow.Options{Zone: seamtest.Zone}), region: flow.NewRegion(term, pal, fixed(width)), term: term,
		screen: flow.Screen{Width: width, Height: height},
	}
}

// play settles each of entries in turn, as watch replays a run it joins:
// every row settled so far, then, once caught up, the block.
func (d *drawing) play(entries []seam.Entry) *drawing {
	d.t.Helper()
	for _, e := range entries {
		d.must(d.region.Draw(d.view.Settle(e, d.screen.Width), nil))
	}
	return d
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

// fromLastHeader is the terminal's text and cells from the last row that
// opens on the run's header: the frame of a run's last phase.
func (d *drawing) fromLastHeader() string {
	d.t.Helper()
	g := d.term.Grid()
	from := 0
	for i, text := range g.Text() {
		if strings.HasPrefix(text, " terrace ─ ") {
			from = i
		}
	}
	return g[from:].ANSI()
}

// summarised holds watch-join-* by all but the next slice's part of it:
// joining at the apply, it replays the summary, the question's answer and
// the sign-in, from the round's header to the blank row after signed in.
var summarised = frametest.Disagreement{
	Why: "watch-join-* replays the summary, the answer and the sign-in, which the next slice draws",
	Held: func(g frametest.Grid) frametest.Grid {
		text := g.Text()
		from := slices.IndexFunc(text[1:], func(r string) bool { return strings.HasPrefix(r, " terrace ─ ") }) + 1
		to := slices.IndexFunc(text, func(r string) bool { return strings.HasPrefix(r, " ✓ signed in") }) + 2
		if from < 1 || to < from {
			return g
		}
		return slices.Concat(g[:from], g[to:])
	},
}

// disagreeing are the frames known to disagree with what draws them: each
// a finding reported, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{
	"watch-join-52": summarised, "watch-join-73": summarised, "watch-join-108": summarised,
}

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
		drawn[name("apply")] = draw(t, w, tall, nordfox).
			play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).fromLastHeader()
		drawn[name("failure")] = draw(t, w, tall, nordfox).play(failed.Entries).fromLastHeader()
		drawn[name("idle")] = idleAt(t, w, tall).ANSI()
		if w == 138 {
			continue
		}
		drawn[name("apply-free")] = draw(t, w, tall, nordfox).
			play(p2g7.Until(seamtest.P2G7Applying)).at(seamtest.P2G7Applying).term.ANSI()
		drawn[name("round2-plan")] = draw(t, w, tall, nordfox).
			play(k7f2.Until(seamtest.K7F2Round2Planning)).at(seamtest.K7F2Round2Planning).fromLastHeader()
		ctrlc := draw(t, w, tall, nordfox).play(k7f2.Until(seamtest.K7F2Applying))
		ctrlc.view.SetDetaching(true)
		drawn[name("ctrlc")] = ctrlc.at(seamtest.K7F2Applying).fromLastHeader()
		drawn[name("detached")] = detachedAt(t, w, tall, k7f2).fromLastHeader()
		drawn[name("watch-join")] = draw(t, w, tall, nordfox).
			play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).term.ANSI()
	}
	dayfox := ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeLight}
	drawn["apply-108-dayfox"] = draw(t, 108, tall, dayfox).
		play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).fromLastHeader()
	for _, size := range [][2]int{{138, 15}, {73, 11}, {73, 10}, {52, 14}, {52, 10}} {
		d := draw(t, size[0], size[1], nordfox).play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying)
		drawn["short-"+itoa(size[0])+"x"+itoa(size[1])] = d.term.ScreenANSI()
	}
	frametest.Check(t, framesDir, drawn, disagreeing)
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
		Last: &flow.LastRun{Code: "k7f2", Verb: "apply", Target: "acme-prod/production", State: seam.StateDone, At: seamtest.At(14, 26, 2)},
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
