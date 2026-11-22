// Package flow draws a run in the terminal's normal flow, as it happens,
// from the run's own events (design/terminal-ui.md, "The live region"):
// what has settled prints once and stays in the scrollback, and a live
// block at the foot redraws in place. A View turns events into the rows
// they settle and the block as it stands; a Region writes them to a
// terminal with the live block, and Lines to one without it, or as plain
// text. Every input that moves a frame, the clock, the spinner's frame,
// the terminal's size and its colours, is given, so a frame draws the
// same every time.
package flow

import (
	"slices"
	"strconv"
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
	// Now is the clock rows settle by, which a summary's expiry counts down
	// from; nil reads the time of the event that settles them.
	Now func() time.Time
	// From is the round whose summary the view opens at, under the run's
	// header, as approve does: nothing before it settles. 0 opens at the
	// run's start.
	From int
	// Approving is whether the view is approve's: it ends once the run is
	// approved and needs no more of the person, on how to follow it.
	Approving bool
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
	// names are each unit's name as views show it, and nameWidth the
	// longest, which sets a unit row's columns.
	names     map[unit.Path]string
	nameWidth int
	// asked is whether a question was approved, so the apply opens on the
	// run's header.
	asked   bool
	summary *seam.Summary
	// notes are the agent's notes held for the summary.
	notes   []heldNote
	planned map[unit.Path]seam.UnitPlanned
	// question is the question put and not yet answered, nil where none
	// is; answer is the last answer, and cancel the cancel that landed.
	question *seam.ApprovalWaiting
	answer   *seam.Entry
	cancel   *seam.Entry
	// asks is how many questions the run has put, and questionAsRows the
	// one that settled as rows, where no block could hold it.
	asks, questionAsRows int
	// need and expiresAt are what the last question asked for, and when
	// its plan expires.
	need      seam.Need
	expiresAt time.Time
	// signingIn is whether the run waits for the delete sign-in, its click
	// given, and signInRound the round it was given in; cancelAsked whether
	// the person cancelled at Ctrl-C's question, whose answer settles as
	// the cancel lands.
	signingIn, cancelAsked bool
	signInRound            int
	// signInProfile is the delete sign-in's profile, as the question named
	// it, and signIn the device sign-in this view shows for it, which is
	// the view's own and never the record's (5.5.8).
	signInProfile config.ProfileName
	signIn        viewSignIn
	// heldBy is the run that holds the units the offer up would apply, as
	// taking it found, empty for none.
	heldBy seam.Code
	// nextRound are the units that wait for the round after the one that
	// finished last, with why.
	nextRound []seam.UnitWait
	// opened is whether the view has come to the summary it opens at,
	// where it opens at one.
	opened bool
	// unsaid is the summary taken but not yet settled, and when it came:
	// it settles as the next event comes, with the need of its round's
	// question where that's the event, as a round within the delete
	// sign-in's keys' life asks for the click alone (4.5.8).
	unsaid   *seam.Summary
	unsaidAt time.Time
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

// phase is the part of the run the live block draws: a round's plan or
// its apply.
type phase struct {
	live  bool
	kind  seam.Phase
	round int
	// began is when the run's view of it began, which its elapsed time
	// counts from.
	began time.Time
	// units are the phase's units, in run order.
	units []unit.Path
	// progress is the engine's last word on the phase's progress, and
	// progressAt when it came.
	progress   *seam.Progress
	progressAt time.Time
	started    map[unit.Path]*runningUnit
	running    []unit.Path
	settled    map[unit.Path]bool
	// noChanges are the units planned, or applied, with no changes, in
	// the order they settled.
	noChanges []unit.Path
	// waiting are the units of the round's plan that wait for the next
	// round, in run order.
	waiting []unit.Path
}

type runningUnit struct {
	started time.Time
	line    string
	lineAt  time.Time
}

// NewView is a view of a run, worded with opt.
func NewView(opt Options) *View {
	if opt.Zone == nil {
		opt.Zone = time.UTC
	}
	return &View{opt: opt, run: opt.Run, names: map[unit.Path]string{}, planned: map[unit.Path]seam.UnitPlanned{}, blankAbove: true}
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

func (v *View) form(width int) form { return formAt(width, v.nameWidth) }

// take settles e on s, and moves the view on.
func (v *View) take(s *sheet, e seam.Entry) {
	v.sayUnsaid(s, e)
	switch ev := e.Event.(type) {
	case seam.RunStarted:
		v.start(s, ev, e.Time)
	case seam.UnitStarted:
		v.unitStarted(ev, e.Time)
	case seam.UnitOutput:
		if u := v.phase.started[ev.Unit]; u != nil {
			u.line, u.lineAt = ink.Verbatim(ev.Line), e.Time
		}
	case seam.UnitPlanned:
		v.unitPlanned(s, ev)
	case seam.UnitApplied:
		v.unitApplied(s, ev)
	case seam.UnitFailed:
		v.unitFailed(s, ev)
	case seam.UnitSkipped:
		v.unitSkipped(s, ev)
	case seam.Progress:
		if ev.Phase == v.phase.kind && ev.Round == v.phase.round {
			v.phase.progress, v.phase.progressAt = &ev, e.Time
		}
	case seam.Summary:
		v.summary = &ev
		v.phase.live = false
		v.unsaid, v.unsaidAt = &ev, v.now(e.Time)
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
		v.applyStarted(s, ev, e.Time)
	case seam.CancelRequested:
		v.cancel = &e
		v.cancelled(s, e.Time)
	case seam.RoundFinished:
		v.roundFinished(s, ev)
	case seam.RunFinished:
		v.phase.live = false
		v.question, v.signingIn = nil, false
		v.finished = true
		v.releaseNotes(s)
		v.close(s, ev, e.Time)
	}
}

// start is the run's header and its start line.
func (v *View) start(s *sheet, ev seam.RunStarted, at time.Time) {
	v.run = ev
	for _, u := range ev.Units {
		name := ink.Verbatim(u.Name)
		v.names[u.Path] = name
		v.nameWidth = max(v.nameWidth, ink.Width(name))
	}
	s.f = v.form(s.f.width)
	kind := seam.PhasePlan
	if ev.Levels.For(ev.Verb) == config.LevelAllow && ev.Verb != config.VerbPlan {
		kind = seam.PhaseApply
	}
	v.begin(kind, 1, at, v.paths())
	if v.opt.Below {
		s.gap(1)
	}
	rest := v.runHeader(s)
	s.gap(1)
	started := []group{
		{ink.S("started "+Clock(at, v.opt.Zone)+" by "+who(ev.By), ink.Plain)},
		{ink.S("tier "+ink.Verbatim(string(ev.Tier)), ink.Plain)},
	}
	for _, flag := range flagWords(ev.Flags) {
		started = append(started, group{ink.S(flag, ink.Plain)})
	}
	started = append(started, group{ink.S(units(ev.Count), ink.Plain)})
	s.groups(1, append(started, rest...))
	s.gap(1)
}

// flagWords are the flags a run was started with, as its start line
// names them.
func flagWords(f seam.Flags) []string {
	var out []string
	for _, flag := range []struct {
		set  bool
		word string
	}{{f.WithDeps, "--with-deps"}, {f.Local, "--local"}, {f.Affected, "--affected"}} {
		if flag.set {
			out = append(out, flag.word)
		}
	}
	return out
}

// runHeader is the run's header: its verb and target, and on the right
// its region and code, or its code alone where that's all the room
// allows. It's the groups the header had no room for, which join the
// line under it.
func (v *View) runHeader(s *sheet) []group {
	code := ink.S(string(v.run.Code), ink.Bold)
	verb := string(v.run.Verb)
	target := ink.CutPath(v.target(v.run.Target), s.titleRoom(code)-ink.Width(verb)-1)
	left := []ink.Span{ink.S(verb, ink.Bold), ink.S(" ", ink.Plain), ink.S(target, ink.Plain)}
	region := ink.Verbatim(v.run.Region)
	if region == "" {
		s.header(left, []ink.Span{code})
		return nil
	}
	if s.header(left, []ink.Span{ink.S(region+" · ", ink.Faint), code}, []ink.Span{code}) == 0 {
		return nil
	}
	return []group{{ink.S(region, ink.Faint)}}
}

// target is p as commands and the header write it.
func (v *View) target(p unit.Path) string {
	if v.opt.Target != nil {
		return ink.Verbatim(v.opt.Target(p))
	}
	return ink.Verbatim(p.String())
}

// paths are the run's units in run order.
func (v *View) paths() []unit.Path {
	out := make([]unit.Path, len(v.run.Units))
	for i, u := range v.run.Units {
		out[i] = u.Path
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

// begin starts the live block's phase: a round's plan or apply of units,
// its time counted from began.
func (v *View) begin(kind seam.Phase, round int, began time.Time, units []unit.Path) {
	v.phase = phase{
		live: true, kind: kind, round: round, began: began, units: units,
		started: map[unit.Path]*runningUnit{}, settled: map[unit.Path]bool{},
	}
}

func (v *View) unitStarted(ev seam.UnitStarted, at time.Time) {
	if ev.Phase != v.phase.kind || ev.Round != v.phase.round {
		began := v.phase.began
		v.begin(ev.Phase, ev.Round, began, v.paths())
	}
	if _, ok := v.phase.started[ev.Unit]; ok {
		return
	}
	v.phase.started[ev.Unit] = &runningUnit{started: at}
	v.phase.running = append(v.phase.running, ev.Unit)
}

// settle takes a unit out of the units running. A unit settled already
// in the phase has a later word, which replaces the earlier: it leaves the
// no-changes and round-2 lines, and its row prints again below, as a
// correction, since the scrollback can't be erased.
func (v *View) settle(u unit.Path) {
	is := func(p unit.Path) bool { return p == u }
	if v.phase.settled[u] {
		v.phase.noChanges = slices.DeleteFunc(v.phase.noChanges, is)
		v.phase.waiting = slices.DeleteFunc(v.phase.waiting, is)
	}
	v.phase.settled[u] = true
	v.phase.running = slices.DeleteFunc(v.phase.running, is)
}

// unitPlanned settles a unit's plan in round 1: a unit with changes as ●,
// one planned against mock outputs as ↻, and one with none adds to the
// no-changes count. A later round's summary says what it planned.
func (v *View) unitPlanned(s *sheet, ev seam.UnitPlanned) {
	v.planned[ev.Unit] = ev
	v.settle(ev.Unit)
	if ev.Round != 1 {
		return
	}
	counts := countSpans(seam.Count(ev.Changes))
	switch {
	case ev.Wait != nil:
		v.phase.waiting = append(v.phase.waiting, ev.Unit)
		round2Row(s, v.name(ev.Unit), counts, Duration(ev.Duration), waits(ev.Wait, v.name))
	case len(ev.Changes) > 0:
		unitRow{mark: markPlanned, name: v.name(ev.Unit), pen: ink.Bold, counts: counts,
			items: changeItems(ev.Changes), time: Duration(ev.Duration)}.write(s)
	case len(ev.Outputs) > 0:
		unitRow{mark: markPlanned, name: v.name(ev.Unit), pen: ink.Bold,
			groups: []group{{ink.S("changes its outputs", ink.Plain)}}, time: Duration(ev.Duration)}.write(s)
	default:
		v.phase.noChanges = append(v.phase.noChanges, ev.Unit)
	}
}

func changeItems(changes []seam.Change) func(int, form) []ink.Span {
	return func(room int, f form) []ink.Span { return items(changes, room, f) }
}

// unitApplied settles a unit applied as ✓; one that changed nothing adds
// to the no-changes count, as in a plan.
func (v *View) unitApplied(s *sheet, ev seam.UnitApplied) {
	v.settle(ev.Unit)
	if len(ev.Changes) == 0 {
		v.phase.noChanges = append(v.phase.noChanges, ev.Unit)
		return
	}
	unitRow{mark: markApplied, name: v.name(ev.Unit), pen: ink.Bold, counts: countSpans(seam.Count(ev.Changes)),
		items: changeItems(ev.Changes), time: Duration(ev.Duration)}.write(s)
}

// unitFailed settles a unit that failed as ✗, its name red: failed, how
// many of its changes applied, and what didn't, then the tools'
// diagnostic, verbatim, behind a red gutter.
func (v *View) unitFailed(s *sheet, ev seam.UnitFailed) {
	v.settle(ev.Unit)
	words := []group{{ink.S("failed", ink.RedPen)}}
	if ev.Phase == seam.PhaseApply && ev.Planned > 0 {
		words = append(words, group{ink.S(appliedOf(ev.Applied, ev.Planned), ink.Plain)})
	}
	for _, c := range ev.NotApplied {
		words = append(words, group{ink.S(ink.Verbatim(c.Address)+" "+notDone(c.Kind), ink.Plain)})
	}
	unitRow{mark: markFailed, name: v.name(ev.Unit), pen: ink.RedBold, counts: countSpans(v.plannedTotals(ev.Unit)),
		groups: words, time: Duration(ev.Duration)}.write(s)
	diagnostic(s, ev.Diagnostic)
}

func appliedOf(applied, planned int) string {
	return strconv.Itoa(applied) + " of " + plural(planned, "change", "changes") + " applied"
}

// diagnostic writes the tools' diagnostic under a failed unit: a red
// gutter at column 3, the text from column 5, every character kept,
// wrapping at a space where it can. A line that starts with the tool's own
// "│ " hangs its wrapped part two columns further in.
func diagnostic(s *sheet, lines []string) {
	for _, line := range lines {
		line = ink.Verbatim(line)
		hang := 0
		if len(line) >= len("│ ") && line[:len("│ ")] == "│ " {
			hang = 2
		}
		for i, part := range ink.HardWrap(line, s.f.end()-5-hang) {
			row := s.line()
			row.Put(3, "┃", ink.RedPen)
			x := 5
			if i > 0 {
				x += hang
			}
			row.Put(x, part, ink.Plain)
			s.next()
		}
	}
}

// unitSkipped settles a unit that didn't run because one it needs failed,
// as ⊘, its counts faint.
func (v *View) unitSkipped(s *sheet, ev seam.UnitSkipped) {
	v.settle(ev.Unit)
	unitRow{mark: markSkipped, name: v.name(ev.Unit), pen: ink.Bold, counts: faintCounts(v.plannedTotals(ev.Unit)),
		groups: []group{{ink.S("didn't run", ink.RedPen)}, {ink.S("needs "+v.name(ev.Needs)+", which failed", ink.Faint)}}}.write(s)
}

// plannedTotals are the counts of a unit's latest plan.
func (v *View) plannedTotals(u unit.Path) seam.Totals { return seam.Count(v.planned[u].Changes) }

// applyStarted begins a round's apply, its plan ended: the notes held for
// a summary it never printed print first. Where a question was approved,
// the first round's apply opens on the run's header, then its line.
func (v *View) applyStarted(s *sheet, ev seam.ApplyStarted, at time.Time) {
	v.releaseNotes(s)
	began := v.phase.began
	if ev.Round == 1 && v.asked {
		began = at
	}
	v.begin(seam.PhaseApply, ev.Round, began, v.applying(ev.Round))
	for _, u := range v.phase.units {
		if p, ok := v.planned[u]; ok && p.Round == ev.Round && p.Wait != nil {
			v.phase.waiting = append(v.phase.waiting, u)
		}
	}
	if ev.Round != 1 || !v.asked {
		return
	}
	if !v.blankAbove {
		s.gap(1)
	}
	rest := v.runHeader(s)
	s.gap(1)
	line := []group{{ink.S("approved "+Clock(at, v.opt.Zone), ink.Plain)}}
	if v.summary != nil && v.summary.Rounds > 1 {
		line = append(line, group{ink.S("round 1 of "+strconv.Itoa(v.summary.Rounds), ink.Plain)})
	}
	if v.summary != nil {
		line = append(line,
			group{ink.S(plural(len(v.summary.Units), "unit to apply", "units to apply"), ink.Plain)},
			group{ink.S(strconv.Itoa(len(v.summary.Unchanged))+" unchanged", ink.Faint)})
	}
	s.groups(1, append(line, rest...))
	s.gap(1)
}

// applying are the units a round's apply takes, in run order: those its
// summary has changes for, or with no summary, as where Terragrunt plans as
// it applies, every unit of the run.
func (v *View) applying(round int) []unit.Path {
	if v.summary == nil || v.summary.Round != round {
		return v.paths()
	}
	changed := map[unit.Path]bool{}
	for _, u := range v.summary.Units {
		changed[u.Unit] = true
	}
	var out []unit.Path
	for _, p := range v.paths() {
		if changed[p] {
			out = append(out, p)
		}
	}
	return out
}

// roundFinished settles a round's end where another follows: its units
// that wait for the next round, then the round's line. The next round's
// plan begins.
func (v *View) roundFinished(s *sheet, ev seam.RoundFinished) {
	v.phase.live = false
	v.nextRound = ev.Waiting
	if len(ev.Waiting) == 0 {
		return
	}
	waiting := make([]unit.Path, len(ev.Waiting))
	for i, w := range ev.Waiting {
		waiting[i] = w.Unit
		round2Row(s, v.name(w.Unit), nil, "", waits(&w.Wait, v.name))
	}
	s.gap(1)
	row := s.line()
	row.Put(1, markApplied.Text, markApplied.Pen)
	took := Duration(ev.Duration)
	row.Right(s.f.end(), ink.S(took, ink.Faint))
	rounds := ev.Round + 1
	if v.summary != nil {
		rounds = max(rounds, v.summary.Rounds)
	}
	applied := append(group{ink.S(units(len(ev.Applied))+" applied", ink.Plain), ink.S("  ", ink.Plain)},
		countSpans(ev.Totals)...)
	s.groups(3, []group{{ink.S("round "+strconv.Itoa(ev.Round)+" of "+strconv.Itoa(rounds)+" done", ink.Bold)}, applied},
		firstEnd(s.f.end()-ink.Width(took)-2))
	s.gap(1)
	v.begin(seam.PhasePlan, ev.Round+1, v.phase.began, waiting)
}
