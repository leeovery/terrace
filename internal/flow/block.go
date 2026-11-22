package flow

import (
	"slices"
	"strconv"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Screen is the terminal a block is drawn for: its size, a height of 0
// where it gives none.
type Screen struct {
	Width, Height int
	// Background is whether the process is in the terminal's background.
	Background bool
}

// noHeight is the height taken where the terminal gives none.
const noHeight = 24

// leastBlockRows is the least height a terminal draws a live block at;
// below it, or below the flow's least width, rows settle with no block
// (design/terminal-ui.md, "Narrow, short or dumb terminals").
const leastBlockRows = 10

// Roomy reports whether a terminal of s has room for a live block: a size
// of zero is one the terminal didn't give, and a process in the
// terminal's background has none, as its block would draw over the shell.
func (s Screen) Roomy() bool {
	return !s.Background && (s.Width == 0 || s.Width >= LeastWidth) && (s.Height == 0 || s.Height >= leastBlockRows)
}

// cap is the most rows the live block may take: the terminal's height less
// one, since the cursor can't go back into rows scrolled away.
func (s Screen) cap() int {
	h := s.Height
	if h <= 0 {
		h = noHeight
	}
	return h - 1
}

// How long a running unit's output marks it: a line within freshFor is
// new, and none for quietAfter is quiet.
const (
	freshFor   = 2 * time.Second
	quietAfter = 30 * time.Second
)

// runKeys are the keys a run's view takes while its block is live.
var runKeys = []key{{"ctrl-c", "detach or cancel"}, {"l", "log"}, {"s", "show"}}

// detachKeys are the Ctrl-C question's keys.
var detachKeys = []key{{"d", "detach"}, {"c", "cancel"}, {"esc", "back"}}

// Live reports whether the run has a live block now: a round planning or
// applying, its question up, or the wait for the sign-in after the click.
func (v *View) Live() bool { return v.phase.live || v.asking() || v.signingIn && !v.opt.KeysUnread }

// Finished reports whether the run's close has settled: nothing more
// draws.
func (v *View) Finished() bool { return v.finished }

// Detaching reports whether the Ctrl-C question is up.
func (v *View) Detaching() bool { return v.detaching }

// PutQuestion puts the Ctrl-C question up in the key line's place.
func (v *View) PutQuestion() { v.detaching = true }

// TakeQuestionDown takes the Ctrl-C question down, as an answer or Esc
// does.
func (v *View) TakeQuestionDown() { v.detaching, v.askedAsRows = false, false }

// Asked reports whether the Ctrl-C question up has settled as rows.
func (v *View) Asked() bool { return v.askedAsRows }

// Block is the live block as it stands at t, for screen: never taller than
// the terminal less one row, giving way where it must in the order the
// design gives, with a blank row above it where there's room and the row
// settled last isn't one. It's empty where the run has no live block.
func (v *View) Block(screen Screen, t Tick) []ink.Row {
	var rows []ink.Row
	switch {
	case v.phase.live:
		rows = v.phaseBlock(screen, t)
	case v.asking():
		s := newSheet(v.form(screen.Width))
		v.questionBlock(s)
		rows = s.done()
	case v.Live():
		s := newSheet(v.form(screen.Width))
		v.signInBlock(s, t)
		rows = s.done()
	default:
		return nil
	}
	limit := screen.cap()
	if len(rows) > limit {
		rows = append(slices.Clone(rows[:max(limit-1, 0)]), rows[len(rows)-1])
	}
	if !v.blankAbove && len(rows)+1 <= limit {
		rows = append([]ink.Row{{}}, rows...)
	}
	return rows
}

// phaseBlock is a round's live block, giving way short of rows in the
// order the design gives.
func (v *View) phaseBlock(screen Screen, t Tick) []ink.Row {
	f := v.form(screen.Width)
	limit := screen.cap()
	var gave giving
	keep := len(v.phase.running)
	rows := v.block(f, t, gave, keep)
	for _, step := range []giving{giveBlank, giveLines, giveRunning, giveRollups} {
		if len(rows) <= limit {
			break
		}
		if step == giveLines && !f.narrow {
			continue
		}
		gave |= step
		rows = v.block(f, t, gave, keep)
		for step == giveRunning && len(rows) > limit && keep > 0 {
			keep--
			rows = v.block(f, t, gave, keep)
		}
	}
	// The joined line frees rows: running units folded give them back.
	for gave&giveRollups != 0 && keep < len(v.phase.running) {
		more := v.block(f, t, gave, keep+1)
		if len(more) > limit {
			break
		}
		keep, rows = keep+1, more
	}
	return rows
}

// giving is what the block has given way, short of rows.
type giving uint8

// What a block gives way, in order (design/terminal-ui.md, "Its height").
const (
	giveBlank   giving = 1 << iota // the blank row above the keys
	giveLines                      // below the narrow width, running units' output and rollups' names
	giveRunning                    // the running units past the room, folded into one line
	giveRollups                    // the queued, no-changes and round-2 lines, joined into one
)

// block lays the block out at f and t, having given way gave, keeping keep
// of its running units on lines of their own.
func (v *View) block(f form, t Tick, gave giving, keep int) []ink.Row {
	s := newSheet(f)
	v.progress(t).write(s)
	names := v.namesOf
	if gave&giveLines != 0 {
		names = func([]unit.Path) []string { return nil }
	}
	running := v.phase.running
	for _, u := range running[:min(keep, len(running))] {
		l := v.live(u, t)
		l.showLine = gave&giveLines == 0
		l.write(s, t.Frame)
	}
	if folded := running[min(keep, len(running)):]; len(folded) > 0 {
		label := strconv.Itoa(len(folded)) + " running"
		if keep > 0 {
			label = strconv.Itoa(len(folded)) + " more running"
		}
		rollup(s, spin(t.Frame), label, ink.Faint, names(folded))
	}
	if gave&giveRollups != 0 {
		v.joinedRollups(s)
	} else {
		v.rollups(s, names)
	}
	if v.opt.KeysUnread {
		return s.done()
	}
	if gave&giveBlank == 0 {
		s.gap(1)
	}
	v.foot(s)
	return s.done()
}

// progress is the phase's progress line at t: its counts from the
// engine's progress where it has one, which has the final word, else from
// what has settled; and the engine's estimate of what's left, counted
// down from when it came, gone once it's run out.
func (v *View) progress(t Tick) progress {
	ph := v.phase
	p := progress{done: len(ph.settled), total: len(ph.units), verb: "planned", elapsed: t.Now.Sub(ph.began)}
	running, queued, noChanges := len(ph.running), len(v.queued()), len(ph.noChanges)
	if pr := ph.progress; pr != nil {
		p.done, p.total = pr.Done, pr.Total
		running, queued, noChanges = pr.Running, pr.Queued, pr.NoChanges
		if left := pr.Estimate - t.Now.Sub(ph.progressAt); pr.Estimate > 0 && left.Round(time.Second) > 0 {
			p.estimate = left
		}
	}
	working := "planning"
	if ph.kind == seam.PhaseApply {
		p.verb, working = "applied", "running"
	}
	counts := []struct {
		n    int
		word string
	}{
		{running, working},
		{queued, "queued"},
		{noChanges, "no changes"},
		{len(v.blockWaiting()), "for round 2"},
	}
	for _, c := range counts {
		if c.n > 0 {
			p.middle = append(p.middle, strconv.Itoa(c.n)+" "+c.word)
		}
	}
	return p
}

// live is a running unit as it stands at t.
func (v *View) live(u unit.Path, t Tick) liveUnit {
	r := v.phase.started[u]
	l := liveUnit{name: v.name(u), line: r.line, showLine: true, took: t.Now.Sub(r.started)}
	last := r.started
	if !r.lineAt.IsZero() {
		last = r.lineAt
		l.fresh = t.Now.Sub(r.lineAt) < freshFor
	}
	if since := t.Now.Sub(last); since >= quietAfter {
		l.quiet = since
	}
	return l
}

// queued are the phase's units not started, settled or waiting, in run
// order.
func (v *View) queued() []unit.Path {
	ph := v.phase
	var out []unit.Path
	for _, u := range ph.units {
		if _, started := ph.started[u]; started || ph.settled[u] || slices.Contains(ph.waiting, u) {
			continue
		}
		out = append(out, u)
	}
	return out
}

// blockWaiting are the units the block shows waiting for the next round:
// an apply's. A plan's have settled above it already.
func (v *View) blockWaiting() []unit.Path {
	if v.phase.kind != seam.PhaseApply {
		return nil
	}
	return v.phase.waiting
}

// namesOf are the names of us.
func (v *View) namesOf(us []unit.Path) []string {
	names := make([]string, len(us))
	for i, u := range us {
		names[i] = v.name(u)
	}
	return names
}

// rollups are the block's folded lines: the units with no changes, the
// queue, then an apply's units waiting for round 2.
func (v *View) rollups(s *sheet, names func([]unit.Path) []string) {
	if n := v.phase.noChanges; len(n) > 0 {
		rollup(s, markNoChanges, strconv.Itoa(len(n))+" no changes", ink.Faint, names(n))
	}
	if q := v.queued(); len(q) > 0 {
		rollup(s, markQueued, strconv.Itoa(len(q))+" queued", ink.Faint, names(q))
	}
	for _, u := range v.blockWaiting() {
		why := "waits for the next round"
		if p, ok := v.planned[u]; ok && p.Wait != nil {
			why = waits(p.Wait, v.name)
		}
		round2Row(s, v.name(u), nil, "", why)
	}
}

// joinedRollups are the block's folded lines joined into one, short of
// rows.
func (v *View) joinedRollups(s *sheet) {
	var parts []ink.Span
	add := func(m ink.Span, label string, pen ink.Pen) {
		if len(parts) > 0 {
			parts = append(parts, sep)
		}
		parts = append(parts, m, ink.S(" "+label, pen))
	}
	if n := len(v.phase.noChanges); n > 0 {
		add(markNoChanges, strconv.Itoa(n)+" no changes", ink.Faint)
	}
	if n := len(v.queued()); n > 0 {
		add(markQueued, strconv.Itoa(n)+" queued", ink.Faint)
	}
	if n := len(v.blockWaiting()); n > 0 {
		add(markRound2, strconv.Itoa(n)+" for round 2", ink.Plain)
	}
	if len(parts) > 0 {
		s.line().Run(1, parts...)
		s.next()
	}
}

// foot is the block's last lines: the key line, or the Ctrl-C question in
// its place; where the question has settled as rows above, the keys that
// answer it alone.
func (v *View) foot(s *sheet) {
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	default:
		s.keyLine(runKeys)
	}
}

// ask is Ctrl-C's question: whether to detach or cancel, what each does,
// and the keys that answer.
func (v *View) ask(s *sheet) {
	s.line().Put(1, v.detachQuestion(), ink.Bold)
	s.next()
	for _, line := range ink.Wrap(v.detachWhy(), s.f.end()-1) {
		s.line().Put(1, line, ink.Faint)
		s.next()
	}
	s.keyLine(detachKeys)
}

// Ask is the rows Ctrl-C's question settles where no live block can hold
// it: a terminal too narrow, too short or too dumb for one asks it once,
// and it's answered below. A block drawn while it's up draws its keys
// alone.
func (v *View) Ask(width int) []ink.Row {
	v.askedAsRows = true
	s := newSheet(v.form(width))
	if !v.blankAbove {
		s.gap(1)
	}
	v.ask(s)
	return v.settled(s)
}

// detachQuestion is Ctrl-C's question.
func (v *View) detachQuestion() string {
	return "Detach from " + string(v.run.Code) + ", or cancel it?"
}

// CancelAsked takes Ctrl-C's question down as the person cancels at it:
// its answer settles as the cancel lands.
func (v *View) CancelAsked() {
	v.cancelAsked = true
	v.TakeQuestionDown()
}

// detachWhy is what detaching and cancelling each do, with the units
// running now, or where the run waits on a person, nothing running.
func (v *View) detachWhy() string {
	if v.waitsOnPerson() && !v.phase.live {
		return "detach leaves it waiting; cancel ends it now"
	}
	switch n := len(v.phase.running); n {
	case 0:
		return "detach leaves it running; cancel starts no more units"
	case 1:
		return "detach leaves it running; cancel lets the running unit finish, and starts no more"
	default:
		return "detach leaves it running; cancel lets the " + strconv.Itoa(n) + " running units finish, and starts no more"
	}
}
