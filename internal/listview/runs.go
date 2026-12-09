package listview

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// Run is a run as the lists show it: as it stands, its target as commands
// write it, empty where its start can't be read, and the engine's last word
// on the progress of a run under way, nil where none is known.
type Run struct {
	record.RunState
	Target   string
	Progress *seam.Progress
}

// Runs is terrace runs (design/terminal-ui.md, "The lists"): today's runs,
// newest first, with those whose record can't be read, whenever they
// started; or where there are none, the last run before them.
type Runs struct {
	// Repo is the repo's root as people read it, ~/infra.
	Repo  string
	Today []Run
	// Last is the repo's newest run, which the list names where none ran
	// today; nil where it has none.
	Last *flow.LastRun
	When When
}

// Rows are the list laid out at a terminal width columns wide.
func (r Runs) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	header(p, []ink.Span{ink.S("runs", ink.Bold)}, faint(ink.Verbatim(r.Repo)+" · today"), faint("today"))
	if len(r.Today) == 0 {
		p.Line().Put(1, "no runs today", ink.Faint)
		p.Next()
		if l := r.Last; l != nil {
			p.Groups(3, l.Groups(p.End()-3, flow.RunTimes{Ended: r.When.age, Expires: r.When.ahead}))
		}
		return p.Rows()
	}
	p.Write(headedTable(r.Today, p.Width(), r.When))
	p.Gap(1)
	unreadable := 0
	for _, run := range r.Today {
		if run.Unreadable != nil {
			unreadable++
		}
	}
	for _, count := range []string{
		counted(len(r.Today)-unreadable, "run today", "runs today"),
		counted(unreadable, "run whose record can't be read", "runs whose records can't be read"),
	} {
		if count != "" {
			p.Line().Put(1, count, ink.Faint)
			p.Next()
		}
	}
	return p.Rows()
}

// counted is n of a thing, empty where n is none.
func counted(n int, one, many string) string {
	if n == 0 {
		return ""
	}
	return flow.Plural(n, one, many)
}

// The columns a run's row puts its code, verb and target at.
const (
	runCode   = 3
	runVerb   = 9
	runTarget = 17
	runGap    = 2
)

// runForm is the shape runs' rows take: the first that fits.
type runForm int

const (
	// formAll is each run on one line, its changes at the end.
	formAll runForm = iota
	// formLine is each run on one line without its changes.
	formLine
	// formTwo is the run, then how it stands under its target.
	formTwo
	// formThree is the run, its target, then how it stands, each a line.
	formThree
)

// runCells are what a run's row says, worded: who started it as its
// column says it, by, and as its other lines do, startedBy.
type runCells struct {
	mark                      ink.Span
	code, verb, target        string
	what                      ink.Span
	at, by, startedBy         string
	changes                   []ink.Span
	stateX, atX, byX, changeX int
}

// The headings over a run table's columns, where it's headed.
var runHeadings = runCells{code: "run", verb: "verb", target: "target", what: ink.S("state", ink.Faint), at: "started", by: "by"}

// RunTable is runs' rows, a row width columns wide each, as home's recent
// runs list them: the mark, the code, the verb and the target, how the run
// stands, when it started, who started it, and its changes, in columns
// set by the longest of each, in the first form that fits. A run from
// before today reads its start as an age, and its state without a clock
// time. Who started a run reads "by agent" where each run takes a line,
// and "started by the agent" where it takes two or three.
func RunTable(runs []Run, width int, w When) []ink.Row {
	cells := cellsOf(runs, w)
	for i := range cells {
		if cells[i].by != "" {
			cells[i].by = "by " + cells[i].by
		}
	}
	return table(cells, width, nil)
}

// headedTable is runs' rows as terrace runs lists them: as RunTable lays
// them out, but where each run takes a line, under a faint row naming the
// columns, its who column saying only agent or you.
func headedTable(runs []Run, width int, w When) []ink.Row {
	headings := runHeadings
	return table(cellsOf(runs, w), width, &headings)
}

// cellsOf are runs' rows' words at w.
func cellsOf(runs []Run, w When) []runCells {
	cells := make([]runCells, len(runs))
	for i, r := range runs {
		cells[i] = r.cells(w)
	}
	return cells
}

// table is cells' rows, a row width columns wide each, in the first form
// they fit; and where headings are given, their row over them, where each
// run takes a line, their widths setting the columns too.
func table(cells []runCells, width int, headings *runCells) []ink.Row {
	end := width - 1
	laid := cells
	if headings != nil {
		laid = append(slices.Clone(cells), *headings)
	}
	form := layout(laid, end, width < 70)
	var rows []ink.Row
	if headings != nil && (form == formAll || form == formLine) {
		rows = append(rows, laid[len(laid)-1].heading(form))
	}
	for _, c := range laid[:len(cells)] {
		rows = append(rows, c.rows(form, end)...)
	}
	return rows
}

// heading is the faint row of a table's headings, c, at its columns, in
// form, which names the changes' column where it has one.
func (c runCells) heading(form runForm) ink.Row {
	var row ink.Row
	for _, col := range []struct {
		x    int
		text string
	}{{runCode, c.code}, {runVerb, c.verb}, {runTarget, c.target}, {c.stateX, c.what.Text}, {c.atX, c.at}, {c.byX, c.by}} {
		row.Put(col.x, col.text, ink.Faint)
	}
	if form == formAll {
		row.Put(c.changeX, "changes", ink.Faint)
	}
	return row
}

// layout sets cells' columns, and is the first form they fit in before
// end; a narrow table's rows take three lines where they can't take one.
func layout(cells []runCells, end int, narrow bool) runForm {
	most := func(of func(runCells) int) int {
		n := 0
		for _, c := range cells {
			n = max(n, of(c))
		}
		return n
	}
	stateX := runTarget + most(func(c runCells) int { return ink.Width(c.target) }) + runGap
	atX := stateX + most(func(c runCells) int { return ink.Width(c.what.Text) }) + runGap
	byX := atX + most(func(c runCells) int { return ink.Width(c.at) }) + runGap
	by := most(func(c runCells) int { return ink.Width(c.by) })
	changeX := byX + by + runGap
	for i := range cells {
		cells[i].stateX, cells[i].atX, cells[i].byX, cells[i].changeX = stateX, atX, byX, changeX
	}
	switch {
	case changeX+most(func(c runCells) int { return ink.SpansWidth(c.changes) }) <= end:
		return formAll
	case byX+by <= end:
		return formLine
	case !narrow:
		return formTwo
	}
	return formThree
}

// rows are the run's rows in form, ending before end.
func (c runCells) rows(form runForm, end int) []ink.Row {
	var head ink.Row
	head.Put(1, c.mark.Text, c.mark.Pen)
	head.Put(runCode, c.code, ink.Bold)
	head.Put(runVerb, c.verb, ink.Plain)
	if form == formAll || form == formLine {
		head.Put(runTarget, c.target, ink.Plain)
		head.Put(c.stateX, c.what.Text, c.what.Pen)
		head.Put(c.atX, c.at, ink.Faint)
		head.Put(c.byX, c.by, ink.Faint)
		if form == formAll {
			head.Run(c.changeX, c.changes...)
		}
		return []ink.Row{head}
	}
	head.Right(end, ink.S(c.at, ink.Faint))
	p := flow.NewPage(end + 1)
	x := runTarget
	if form == formTwo {
		head.Put(runTarget, ink.CutPath(c.target, end-ink.Width(c.at)-runGap-runTarget), ink.Plain)
	} else {
		x = runCode
		p.Line().Put(runCode, ink.CutPath(c.target, end-runCode), ink.Plain)
		p.Next()
	}
	stands := [][]ink.Span{{c.what}}
	if c.startedBy != "" {
		stands = append(stands, []ink.Span{ink.S(c.startedBy, ink.Faint)})
	}
	if len(c.changes) > 0 {
		stands = append(stands, c.changes)
	}
	p.Groups(x, stands, flow.EndBefore(end))
	return append([]ink.Row{head}, p.Rows()...)
}

// cells are r's row's words at w, who started it bare in its column.
func (r Run) cells(w When) runCells {
	mark, _ := flow.RunMark(r.State)
	what, pen := r.Stands(w)
	c := runCells{
		mark: mark, code: string(r.Code), verb: string(r.Verb), target: ink.Verbatim(r.Target),
		what: ink.S(what, pen), at: w.when(r.StartedAt), changes: flow.CountSpans(r.changes()),
	}
	if r.By != "" {
		c.by, c.startedBy = string(r.By), "started by "+flow.Who(r.By)
	}
	if r.Unreadable != nil {
		c.mark = ink.S("·", ink.Faint)
	}
	return c
}

// Stands is how r stands, in words, and the pen they're in: yellow where
// it waits on a person, red where it failed, faint where it ended
// without applying.
func (r Run) Stands(w When) (string, ink.Pen) {
	if r.Unreadable != nil {
		return "record can't be read", ink.RedPen
	}
	switch r.State {
	case seam.StateWaiting:
		return "waits for " + flow.NeedWords(r.Needs), ink.YellowPen
	case seam.StateSigningIn:
		return "waits for your delete sign-in", ink.YellowPen
	case seam.StatePlanned:
		return "planned · can still be applied", ink.YellowPen
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying:
		return parted(string(r.State), r.Progressed()), ink.Plain
	case seam.StateCancelling:
		return parted(string(r.State), "running units finishing"), ink.Plain
	case seam.StateDone:
		return r.done(w), ink.Plain
	case seam.StateFailed:
		return parted(ended("failed", w.clock(r.EndedAt)), r.failed()), ink.RedPen
	case seam.StateExpired:
		return r.expired(w), ink.Faint
	case seam.StateCancelled:
		return r.stopped("cancelled", w), ink.Faint
	case seam.StateRejected:
		return r.stopped("rejected", w), ink.Faint
	}
	return string(r.State), ink.Plain
}

// done is how a run done reads: a plan whose offer wasn't taken, when it
// was planned; a run of several rounds, how many units it changed over
// how many; any other, how many units it changed.
func (r Run) done(w When) string {
	at := ended("done", w.clock(r.EndedAt))
	switch {
	case !r.Applies():
		return ended("planned", w.clock(r.EndedAt))
	case r.Rounds > 1:
		rounds := strconv.Itoa(r.Rounds) + " rounds"
		if n := r.changed(); n > 0 {
			return parted(at, flow.Plural(n, "unit changed", "units changed")+" over "+rounds)
		}
		return parted(at, rounds)
	}
	return parted(at, r.affected())
}

// expired is how an expired run reads: when, and how far its round had
// come, as its close says it: a plan's offer, or a round, not approved; or
// approved, waiting for the delete sign-in where the round needed one not
// yet given, or else not applied.
func (r Run) expired(w When) string {
	at := ended("expired", w.clock(r.EndedAt))
	switch {
	case !r.approved() && r.Verb == config.VerbPlan:
		return at
	case !r.approved():
		return at + ", not approved"
	case r.Needs == seam.NeedClickAndSignin && !r.SignedIn:
		return parted(at, "waiting for the delete sign-in")
	}
	return parted(at, "approved, not applied")
}

// approved reports whether the run's latest question was approved before
// it ended.
func (r Run) approved() bool {
	return slices.ContainsFunc(r.Answers, func(a record.Answer) bool {
		return a.Answered.Question == r.Question && a.Answered.Answer == seam.AnswerApproved
	})
}

// parted is words, then more after " · " where there's more.
func parted(words, more string) string {
	if more == "" {
		return words
	}
	return words + " · " + more
}

// ended is how a run ended, at clock where it's today's.
func ended(how, clock string) string {
	if clock == "" {
		return how
	}
	return how + " " + clock
}

// stopped is a run a person stopped, how, when and by whom.
func (r Run) stopped(how string, w When) string {
	at, by := r.EndedAt, seam.By("")
	switch {
	case how == "cancelled" && r.Cancel != nil:
		at, by = r.Cancel.At, r.Cancel.Requested.By
	case how == "rejected" && len(r.Answers) > 0:
		last := r.Answers[len(r.Answers)-1]
		at, by = last.At, last.Answered.By
	}
	words := ended(how, w.clock(at))
	if by == "" {
		return words
	}
	return words + " by " + flow.Who(by)
}

// Progressed is how far a run under way has come, as the engine last said,
// empty where it hasn't.
func (r Run) Progressed() string {
	p := r.Progress
	if p == nil || p.Total == 0 {
		return ""
	}
	verb := "planned"
	if p.Phase == seam.PhaseApply {
		verb = "applied"
	}
	return fmt.Sprintf("%d of %s %s", p.Done, flow.Plural(p.Total, "unit", "units"), verb)
}

// affected is how many units a run of several applied changes to, empty
// for a plan whose offer wasn't taken, a run of one unit, and a run that
// changed none.
func (r Run) affected() string {
	if !r.Applies() || r.Count <= 1 {
		return ""
	}
	return counted(r.changed(), "unit changed", "units changed")
}

// changed is how many units the run's close says applied changes.
func (r Run) changed() int {
	if r.Finished == nil {
		return 0
	}
	n := 0
	for _, res := range r.Finished.Results {
		if res.Outcome == seam.OutcomeApplied {
			n++
		}
	}
	return n
}

// failed names the units that failed, empty where the run's close names
// none.
func (r Run) failed() string {
	if r.Finished == nil {
		return ""
	}
	var names []string
	for _, res := range r.Finished.Results {
		if res.Outcome == seam.OutcomeFailed {
			names = append(names, r.name(res))
		}
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, ", ") + " failed"
}

// name is a result's unit as the run's views name it.
func (r Run) name(res seam.Result) string {
	for _, u := range r.Units {
		if u.Path == res.Unit {
			return ink.Verbatim(u.Name)
		}
	}
	return ink.Verbatim(res.Unit.String())
}

// changes are the run's counts: what it applied, where it ended having
// applied, and else what its latest plan would change, as a plan whose
// offer wasn't taken never applies.
func (r Run) changes() seam.Totals {
	if r.Applies() && slices.Contains([]seam.State{seam.StateDone, seam.StateFailed, seam.StateCancelled}, r.State) {
		if r.Finished != nil {
			return r.Finished.Totals
		}
		return seam.Totals{}
	}
	if r.Summary == nil {
		return seam.Totals{}
	}
	return r.Summary.Totals()
}
