// Package flow draws a run in the terminal's normal flow, as it happens,
// from the run's own events (design/terminal-ui.md, "The live region";
// decision 70): a small live block at the foot redraws in place, one
// status row a unit, and what has settled prints once and stays in the
// scrollback: each round's plan at its question, in OpenTofu's own words,
// and the apply's rows with the run's close. A View turns events into the
// rows they settle and the block as it stands; a Region writes them to a
// terminal with the live block, and Lines to one without it, or as plain
// text. Every input that moves a frame, the clock, the spinner's frame,
// the terminal's size and its colours, is given, so a frame draws the
// same every time.
package flow

import (
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Options are what a view words its run with.
type Options struct {
	// Zone is the zone clock times read in.
	Zone *time.Location
	// Target writes a target as commands carry it: from the folder the
	// command runs in. Nil writes it from the repo's root, as the record
	// keeps it.
	Target func(unit.Path) string
	// Run is the run as the view knows it before its record's first event
	// comes: what a detach names, where the person detaches that soon.
	Run seam.RunStarted
	// Below is whether the view draws below another run's, as watch does
	// once the run it followed ends: a blank row comes between.
	Below bool
	// KeysUnread is whether no key is read from the terminal, its stdin
	// being none: Ctrl-C is never asked about, so the key line leaves it out,
	// and no question is put.
	KeysUnread bool
	// Now is the clock rows settle by; nil reads the time of the event
	// that settles them.
	Now func() time.Time
	// From is the round whose plan the view opens at, under the run's
	// title, as approve does: nothing before it settles. 0 opens at the
	// run's start.
	From int
	// Approving is whether the view is approve's: it ends once the run is
	// approved and needs no more of the person, on how to follow it.
	Approving bool
	// Showing is whether the view is show's, printing a run from its
	// record: its close leaves out the step that shows the run.
	Showing bool
}

// Tick is the moment a block is drawn at: the clock, and the spinner's
// frame.
type Tick struct {
	Now   time.Time
	Frame int
}

// View is a run drawn in the flow, from its events in order.
type View struct {
	opt Options
	run seam.RunStarted
	// names are each unit's name as views show it.
	names map[unit.Path]string
	// units are the run's units in run order, and byPath each by its path.
	units  []*unitState
	byPath map[unit.Path]*unitState
	// started is when the run started; begun whether Terragrunt has
	// started any unit yet, until when every unit is starting OpenTofu.
	started time.Time
	begun   bool
	// round and rounds are the round under way and how many the run has,
	// as far as the view knows.
	round, rounds int
	// titled is whether the run's title has settled: until it has, the
	// live block opens on it.
	titled  bool
	summary *seam.Summary
	// notes are the agent's notes held for the round's plan.
	notes []heldNote
	// question is the question put and not yet answered, nil where none
	// is; answer is the last answer, and cancel the cancel that landed.
	question *seam.ApprovalWaiting
	answer   *seam.Entry
	cancel   *seam.Entry
	// asks is how many questions the run has put, and questionAsRows the
	// one that settled as rows, where no block could hold it.
	asks, questionAsRows int
	// need and expiresAt are what the last question asked for, and when
	// its plan expires; lapsed what the view saw of the round as its plan
	// expired: whether its question was answered, and whether it then
	// waited for the delete sign-in.
	need      seam.Need
	expiresAt time.Time
	lapsed    seam.LapseFacts
	// signingIn is whether the run waits for the delete sign-in, its click
	// given, and signInRound the round it was given in; cancelAsked whether
	// the person cancelled at Ctrl-C's question, whose answer shows in its
	// place as the cancel lands, cancelledAt, or below it where it was asked
	// as rows.
	signingIn, cancelAsked, cancelAskedAsRows bool
	signInRound                               int
	cancelledAt                               *time.Time
	// signInProfile is the delete sign-in's profile, as the question named
	// it, and signIn the device sign-in this view shows for it, which is
	// the view's own and never the record's (5.5.8).
	signInProfile config.ProfileName
	signIn        viewSignIn
	// heldBy is the run that holds the units the offer up would apply, as
	// taking it found, empty for none.
	heldBy seam.Code
	// opened is whether the view has come to the round it opens at, where
	// it opens at one.
	opened bool
	// taken is whether a plan's offer was taken, its click landed, as the
	// record holds it (4.2.5): the run applies as an apply does.
	taken bool
	// blankAbove is whether the last row settled is blank, or nothing has
	// settled: blank rows never stack.
	blankAbove bool
	phase      phase
	// detaching is the Ctrl-C question up in the key line's place; asked
	// as rows, that it has settled as rows, where no block could hold it.
	detaching, askedAsRows bool
	// finished is whether the run's close has settled, or approve's view
	// has ended; approved whether that's on the approval it asked for.
	finished, approved bool
}

// phase is what the live block draws the rows of: a round's plan or its
// apply, and its units.
type phase struct {
	live  bool
	kind  seam.Phase
	round int
	// units are the phase's units.
	units map[unit.Path]bool
}

// NewView is a view of a run, worded with opt.
func NewView(opt Options) *View {
	if opt.Zone == nil {
		opt.Zone = time.UTC
	}
	return &View{
		opt: opt, run: opt.Run, names: map[unit.Path]string{}, byPath: map[unit.Path]*unitState{},
		blankAbove: !opt.Below,
	}
}

// Settle takes the run's next event, and is the rows it settles above the
// live block, laid out for a terminal width columns wide. Once the view has
// finished, nothing more settles.
func (v *View) Settle(e seam.Entry, width int) []ink.Row {
	if v.finished {
		return nil
	}
	s := newSheet(v.form(width))
	if sum, ok := e.Event.(seam.Summary); ok && v.opt.From == sum.Round {
		v.opened = true
	}
	v.take(s, e)
	if v.opt.From > 0 && !v.opened {
		return nil
	}
	return v.settled(s)
}

// now is the time rows settle at: the view's clock, or else at, the time
// of the event that settles them.
func (v *View) now(at time.Time) time.Time {
	if v.opt.Now != nil {
		return v.opt.Now()
	}
	return at
}

func (v *View) form(width int) form { return formAt(width) }

// take settles e on s, and moves the view on.
func (v *View) take(s *sheet, e seam.Entry) {
	switch ev := e.Event.(type) {
	case seam.RunStarted:
		v.start(ev, e.Time)
	case seam.UnitStarted:
		v.unitStarted(ev, e.Time)
	case seam.UnitOutput:
		v.unit(ev.Unit).output(ev.Line)
	case seam.UnitPlanned:
		v.unit(ev.Unit).planned(ev)
	case seam.UnitApplied:
		v.unit(ev.Unit).applied(ev)
	case seam.UnitFailed:
		v.unit(ev.Unit).failedWith(ev)
	case seam.UnitSkipped:
		u := v.unit(ev.Unit)
		u.status, u.needs = statusSkipped, ev.Needs
	case seam.UnitExcluded:
		u := v.unit(ev.Unit)
		u.status, u.excluded = statusExcluded, ev.Reason
	case seam.Summary:
		v.summarised(s, ev, v.now(e.Time))
	case seam.NoteAttached:
		v.note(s, ev.Text, e.Time)
	case seam.ApprovalWaiting:
		v.question, v.need, v.expiresAt, v.heldBy = &ev, ev.Needs, ev.ExpiresAt, ""
		v.asks++
	case seam.Answered:
		v.answer = &e
		v.takeAnswer(s, ev, e.Time)
	case seam.SignedIn:
		v.signedIn(s, ev.User, e.Time)
	case seam.ApplyStarted:
		v.applyStarted(s, ev)
	case seam.CancelRequested:
		v.cancel = &e
		v.cancelled(s, e.Time)
	case seam.RoundFinished:
		v.roundFinished(s, ev, e.Time)
	case seam.RunFinished:
		v.runFinished(s, ev, e.Time)
	}
}

// start takes the run's start: every unit starting OpenTofu, and the
// round's plan live, or its apply where its tier lets it apply with no
// approval.
func (v *View) start(ev seam.RunStarted, at time.Time) {
	v.run, v.started, v.round, v.rounds = ev, at, 1, 1
	for _, u := range ev.Units {
		v.names[u.Path] = ink.Verbatim(u.Name)
		v.unit(u.Path).since = at
	}
	kind := seam.PhasePlan
	if ev.Levels.For(ev.Verb) == config.LevelAllow && ev.Verb != config.VerbPlan {
		kind = seam.PhaseApply
	}
	v.begin(kind, 1, v.paths())
}

// unit is the unit at p, made where the run's start didn't name it.
func (v *View) unit(p unit.Path) *unitState {
	if u, ok := v.byPath[p]; ok {
		return u
	}
	u := &unitState{path: p, status: statusStarting}
	if v.begun {
		u.status = statusQueued
	}
	v.units = append(v.units, u)
	v.byPath[p] = u
	return u
}

// paths are the run's units in run order.
func (v *View) paths() []unit.Path {
	out := make([]unit.Path, len(v.units))
	for i, u := range v.units {
		out[i] = u.path
	}
	return out
}

// name is a unit as views show it.
func (v *View) name(p unit.Path) string {
	if n, ok := v.names[p]; ok {
		return n
	}
	return ink.Verbatim(p.String())
}

// target is p as commands and the title write it.
func (v *View) target(p unit.Path) string {
	if v.opt.Target != nil {
		return ink.Verbatim(v.opt.Target(p))
	}
	return ink.Verbatim(p.String())
}

// begin makes the live block a round's plan or apply of units.
func (v *View) begin(kind seam.Phase, round int, units []unit.Path) {
	v.phase = phase{live: true, kind: kind, round: round, units: map[unit.Path]bool{}}
	for _, p := range units {
		v.phase.units[p] = true
	}
}

// unitStarted starts a unit's step. The first unit Terragrunt starts
// queues every unit still starting OpenTofu: from then on, one not
// started waits its turn.
func (v *View) unitStarted(ev seam.UnitStarted, at time.Time) {
	u := v.unit(ev.Unit)
	if !v.begun {
		v.begun = true
		for _, o := range v.units {
			if o != u && o.status == statusStarting {
				o.status = statusQueued
			}
		}
	}
	if ev.Phase != v.phase.kind || ev.Round != v.phase.round {
		v.begin(ev.Phase, ev.Round, v.paths())
	}
	u.start(ev.Phase, at)
}

// summarised takes a round's plan, summed up: where it has anything to
// ask about, the round's plan prints, once, and the live block gives way
// to its question; with nothing to change or ask it goes on, to settle
// with the run's close.
func (v *View) summarised(s *sheet, sum seam.Summary, now time.Time) {
	v.summary, v.round, v.rounds = &sum, sum.Round, max(sum.Rounds, sum.Round)
	if len(sum.Units) > 0 || len(sum.Flags) > 0 || sum.Needs != seam.NeedNone && sum.Needs != "" {
		v.phase.live = false
		v.printRound(s, sum, now)
	}
	if !v.holdsNotes() {
		v.releaseNotes(s)
	}
}

// applyStarted begins a round's apply, its plan ended: the notes held for
// a plan it never printed print first. Its live block holds the units the
// round applies, or with no plan, as where Terragrunt plans as it applies,
// every unit of the run; each planned waits its turn, queued.
func (v *View) applyStarted(s *sheet, ev seam.ApplyStarted) {
	v.releaseNotes(s)
	v.begin(seam.PhaseApply, ev.Round, v.applying(ev.Round))
	for _, u := range v.units {
		if v.phase.units[u.path] && u.status == statusPlanned {
			u.status = statusQueued
		}
	}
}

// applying are the units a round's apply takes, in run order: those its
// plan's summary says it applies, or every unit of the run where it has no
// plan.
func (v *View) applying(round int) []unit.Path {
	if v.summary == nil || v.summary.Round != round {
		return v.paths()
	}
	return v.summary.Applies
}

// roundFinished settles a round's apply where another round follows: its
// rows as they stand, the units for the next round queued for it, then the
// round's line. The next round's plan begins, live.
func (v *View) roundFinished(s *sheet, ev seam.RoundFinished, at time.Time) {
	if len(ev.Waiting) == 0 {
		return
	}
	next := make([]unit.Path, len(ev.Waiting))
	for i, w := range ev.Waiting {
		next[i] = w.Unit
		u := v.unit(w.Unit)
		u.status, u.since = statusQueued, at
		if u.wait == nil {
			wait := w.Wait
			u.wait = &wait
		}
	}
	v.round = ev.Round + 1
	v.rounds = max(v.rounds, v.round)
	v.settleBlock(s, Tick{Now: at})
	n, outputs := 0, false
	for _, p := range ev.Applied {
		n, outputs = n+len(v.unit(p).changes), outputs || v.unit(p).outputs
	}
	s.gap(1)
	s.line().Put(1, markApplied.Text, markApplied.Pen)
	s.groups(3, []group{
		{ink.S("round "+itoa(ev.Round)+" of "+itoa(v.rounds)+" applied", ink.Plain)},
		{ink.S(changesWords(n, outputs), ink.Plain)},
		{ink.S(Elapsed(ev.Duration), ink.Plain)},
	}, PartedBy(ink.S(" · ", ink.Plain)))
	v.begin(seam.PhasePlan, v.round, next)
}

// runFinished settles the run's close: the live block's rows as they
// stand, where it has any, with the units the run never reached, as one
// waiting for a round that never ran, then how the run ended and its next
// steps.
func (v *View) runFinished(s *sheet, ev seam.RunFinished, at time.Time) {
	for _, r := range ev.Results {
		v.unit(r.Unit).ended(r)
		if r.Outcome == seam.OutcomeNotReached && v.phase.units != nil {
			v.phase.units[r.Unit] = true
		}
	}
	v.question, v.signingIn = nil, false
	v.finished = true
	if v.phase.live {
		v.settleBlock(s, Tick{Now: at})
	}
	v.phase.live = false
	v.releaseNotes(s)
	v.close(s, ev, at)
}

// settleBlock settles the live block's rows as they stand at t, its
// spinners stopped: the run's title where it hasn't settled yet, then the
// phase's rows.
func (v *View) settleBlock(s *sheet, t Tick) {
	v.space(s)
	if !v.titled {
		v.settleTitle(s)
		s.gap(1)
	}
	v.settledRows(s, t)
}

// SettleTitle is the run's title and the line under it, to settle where
// no live block shows them: on a terminal too narrow, too short or too
// dumb for one, in its background, or where output isn't a terminal. It's
// nothing before the run starts, or the round the view opens at, and once
// they've settled.
func (v *View) SettleTitle(width int) []ink.Row {
	if v.titled || v.finished || v.started.IsZero() || !v.showing() {
		return nil
	}
	s := newSheet(v.form(width))
	v.settleTitle(s)
	return v.settled(s)
}

// settleTitle settles the run's title and the line under it as the run
// starts.
func (v *View) settleTitle(s *sheet) {
	v.space(s)
	v.title(s, v.startFacts())
	v.titled = v.showing()
}

// showing reports whether what the view settles shows: it has come to
// the round it opens at, where it opens at one.
func (v *View) showing() bool { return v.opt.From == 0 || v.opened }

// space leaves a blank row before what s lays out next, unless the row
// before it is one.
func (v *View) space(s *sheet) {
	if s.y == 0 && !v.blankAbove || s.y > 0 && s.at(s.y-1).Width() > 0 {
		s.gap(1)
	}
}
