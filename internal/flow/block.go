package flow

import (
	"slices"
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

// runKeys are the keys a run's view takes while its rows are live.
var runKeys = []key{{"ctrl-c", "detach or cancel"}}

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
	case v.asking():
		s := newSheet(v.form(screen.Width))
		v.questionBlock(s)
		rows = s.done()
	case v.phase.live:
		rows = v.phaseBlock(screen, t)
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

// giving is what the block has given way, short of rows.
type giving uint8

// What a block gives way, in order (design/terminal-ui.md, "Its height"),
// before its rows fold.
const (
	giveFootBlank  giving = 1 << iota // the blank row above the keys
	giveTitleBlank                    // the blank row under the title
)

// phaseBlock is a round's live block, giving way short of rows: its blank
// rows, then the rows that say least, folded into one line.
func (v *View) phaseBlock(screen Screen, t Tick) []ink.Row {
	f := v.form(screen.Width)
	limit := screen.cap()
	keep := len(v.shown())
	var gave giving
	rows := v.block(f, t, gave, keep)
	for _, step := range []giving{giveFootBlank, giveTitleBlank} {
		if len(rows) <= limit {
			return rows
		}
		gave |= step
		rows = v.block(f, t, gave, keep)
	}
	for len(rows) > limit && keep > 0 {
		keep = max(keep-(len(rows)-limit)-1, 0)
		rows = v.block(f, t, gave, keep)
	}
	return rows
}

// block lays the block out at f and t, having given way gave, keeping
// keep of its units on rows of their own: the run's title until it has
// settled, the units' rows, then, after a blank row, what the round is
// doing, and the key line.
func (v *View) block(f form, t Tick, gave giving, keep int) []ink.Row {
	s := newSheet(f)
	if !v.titled {
		v.title(s, v.startFacts())
		if gave&giveTitleBlank == 0 {
			s.gap(1)
		}
	}
	v.liveRows(s, t, keep)
	if gave&giveFootBlank == 0 {
		s.gap(1)
	}
	row := s.line()
	sp := Spin(t.Frame)
	row.Put(1, sp.Text, sp.Pen)
	row.Put(3, ink.Cut(v.doing()+"…", f.end()-3), ink.Plain)
	s.next()
	if !v.opt.KeysUnread {
		v.foot(s)
	}
	return s.done()
}

// doing is what the round under way is doing: applying, across what;
// planning a later round, which round; or planning the first, what.
func (v *View) doing() string {
	switch {
	case v.phase.kind == seam.PhaseApply:
		return "applying " + v.across()
	case v.phase.round > 1:
		return "planning round " + itoa(v.phase.round) + " of " + itoa(v.rounds)
	}
	return v.planning()
}

// across is what an apply takes in: its one unit's name, or how many.
func (v *View) across() string {
	us := v.shown()
	if len(us) == 1 {
		return v.name(us[0].path)
	}
	return "across " + Plural(len(us), "unit", "units")
}

// planning is what the first round's plan takes in: its one unit's name,
// or how many, and nothing more where it has none. It counts the units
// Terragrunt queued, those its report later says it left out among them,
// since the real build hears of an exclusion only as the plan ends.
func (v *View) planning() string {
	var us []unit.Path
	for _, u := range v.units {
		if v.phase.units[u.path] {
			us = append(us, u.path)
		}
	}
	switch len(us) {
	case 0:
		return "planning"
	case 1:
		return "planning " + v.name(us[0])
	}
	return "planning " + Plural(len(us), "unit", "units")
}

// foot is the block's last lines: the key line, or the Ctrl-C question in
// its place, or that question answered as the cancel landed; where the
// question has settled as rows above, the keys that answer it alone.
func (v *View) foot(s *sheet) {
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	case v.cancelledAt != nil:
		answered(s, []string{v.detachQuestion()}, "cancelled "+Clock(*v.cancelledAt, v.opt.Zone))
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
	v.space(s)
	v.ask(s)
	return v.settled(s)
}

// detachQuestion is Ctrl-C's question.
func (v *View) detachQuestion() string {
	return "Detach from " + string(v.run.Code) + ", or cancel it?"
}

// CancelAsked takes Ctrl-C's question down as the person cancels at it:
// its answer shows in its place as the cancel lands.
func (v *View) CancelAsked() {
	v.cancelAsked, v.cancelAskedAsRows = true, v.askedAsRows
	v.TakeQuestionDown()
}

// detachWhy is what detaching and cancelling each do, with the units
// running now, or where the run waits on a person, nothing running.
func (v *View) detachWhy() string {
	if v.waitsOnPerson() && !v.phase.live {
		return "detach leaves it waiting; cancel ends it now"
	}
	n := 0
	for _, u := range v.shown() {
		if u.status.working() && (u.status != statusStarting || v.begun) {
			n++
		}
	}
	switch n {
	case 0:
		return "detach leaves it running; cancel starts no more units"
	case 1:
		return "detach leaves it running; cancel lets the running unit finish, and starts no more"
	}
	return "detach leaves it running; cancel lets the " + itoa(n) + " running units finish, and starts no more"
}

// cancelled takes a cancel landing at at: on a question up, it ends the
// question, the run's close taking its place; where the person cancelled
// at Ctrl-C's question, its answer shows in that question's place, below
// it where that settled as rows.
func (v *View) cancelled(s *sheet, at time.Time) {
	switch {
	case v.question != nil:
		v.question, v.heldBy = nil, ""
	case v.cancelAsked && v.cancelAskedAsRows:
		v.space(s)
		s.line().Put(1, "cancelled "+Clock(at, v.opt.Zone), ink.Faint)
		s.next()
	case v.cancelAsked:
		v.cancelledAt = &at
	}
	v.cancelAsked, v.signingIn = false, false
}
