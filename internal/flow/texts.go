package flow

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Brief is what the texts outside the terminal word: a run, its latest
// round's summary, its target as commands write it, and the zone clock
// times read in (design/terminal-ui.md, "Text outside the terminal");
// whether the summary's question stands, unanswered; whether it's a
// plan's offer, not yet taken; and whether nothing can approve it, as its
// delete sign-in wasn't set up when the run started (5.1.6).
type Brief struct {
	Run     seam.RunStarted
	Summary seam.Summary
	// Needs is what the run's question asks for, as the record has it.
	// Empty, it's the plan's.
	Needs         seam.Need
	Target        string
	Zone          *time.Location
	Standing      bool
	Offer         bool
	SignInMissing bool
}

// needs is what the run's question asks for.
func (b Brief) needs() seam.Need {
	if b.Needs != "" {
		return b.Needs
	}
	return b.Summary.Needs
}

// name is a unit of the brief's run as views show it.
func (b Brief) name(p unit.Path) string {
	for _, u := range b.Run.Units {
		if u.Path == p {
			return ink.Verbatim(u.Name)
		}
	}
	return ink.Verbatim(p.String())
}

func (b Brief) zone() *time.Location {
	if b.Zone == nil {
		return time.UTC
	}
	return b.Zone
}

// Compact is the compact summary, which the agent pastes into chat
// unchanged (7.7.1, 7.7.2): plain text, a line per item, with no width of
// its own and clock times alone, since it's read later.
func Compact(b Brief) string {
	sum := b.Summary
	var lines []string
	lines = append(lines, "terrace "+string(b.Run.Code)+" · "+string(b.Run.Verb)+" "+ink.Verbatim(b.Target)+" · tier "+b.tier())
	when := []string{"planned " + Clock(sum.PlannedAt, b.zone())}
	if !sum.ExpiresAt.IsZero() {
		when = append(when, "expires "+Clock(sum.ExpiresAt, b.zone()))
	}
	if needs := b.needs(); needs != seam.NeedNone && needs != "" {
		when = append(when, "needs "+NeedWords(needs))
	}
	lines = append(lines, strings.Join(when, " · "))
	if flags := sorted(sum.Flags); len(flags) > 0 {
		lines = append(lines, "")
		for _, f := range flags {
			lines = append(lines, compactFlag(say(f, sum, b.name)))
		}
	}
	lines = append(lines, "", strings.Join(totalWords(sum.Totals()), " · "))
	change := Plural(len(sum.Units), "unit", "units") + " change"
	if n := len(sum.Unchanged); n > 0 {
		change += ", " + strconv.Itoa(n) + " unchanged"
	}
	lines = append(append(lines, change, ""), b.ending()...)
	return strings.Join(lines, "\n") + "\n"
}

// ending is where the compact summary sends the reader: to approve the
// question that stands, or take the offer, in watch; where nothing can
// approve it, to set the delete sign-in up, then plan again; and where no
// question stands, to see the run in full.
func (b Brief) ending() []string {
	watch := seam.StepCommand(seam.StepKindWatch, b.Run, "")
	switch {
	case !b.Standing:
		return []string{"to see it in full:", seam.StepCommand(seam.StepKindShow, b.Run, "")}
	case b.SignInMissing:
		return []string{"nothing can approve it: its delete sign-in wasn't set up when it started; to set it up, then plan again:", accountsCommand}
	case b.Offer:
		return []string{"to see it in full, and apply it there:", watch}
	}
	return []string{"to see it in full, and approve it there:", watch}
}

// tier is the run's tier as the texts name it.
func (b Brief) tier() string { return ink.Verbatim(string(b.Run.Tier)) }

// compactFlag is a flag on a line of its own: its mark, what it says, its
// unit in brackets, or leading where what it says names no resource, and
// its detail after a colon, or a semicolon where what it says has a colon.
func compactFlag(f said) string {
	line := f.mark.Text + " " + f.what
	switch {
	case f.unit == "":
	case f.unitLeads():
		line = f.mark.Text + " " + f.unit + " " + f.what
	default:
		line += " (" + f.unit + ")"
	}
	if len(f.detail) == 0 {
		return line
	}
	after := ": "
	if strings.Contains(f.what, ":") {
		after = "; "
	}
	return line + after + strings.Join(f.detail, "; ")
}

// totalKinds are the kinds the totals always count; the others join them
// only where there are any.
var totalKinds = []seam.ChangeKind{
	seam.ChangeKindAdd, seam.ChangeKindChange, seam.ChangeKindReplace, seam.ChangeKindDestroy, seam.ChangeKindImport,
}

// kindName is what the totals call changes of kind k.
func kindName(k seam.ChangeKind) string {
	if k == seam.ChangeKindForget {
		return "removed"
	}
	return string(k)
}

// totalWords are the totals' counts, each with its kind's name: the five
// kinds always, a move and a removal where there are any.
func totalWords(t seam.Totals) []string {
	var out []string
	for _, k := range seam.ChangeKinds() {
		n := t.Of(k)
		if n == 0 && !slices.Contains(totalKinds, k) {
			continue
		}
		out = append(out, ChangeMark(k).Text+strconv.Itoa(n)+" "+kindName(k))
	}
	return out
}

// OneLine is the one-line summary, the hook's reason inside Claude Code's
// prompt for terrace approve (7.7.4): the code, verb, target and tier, the
// counts, each red flag by name, the amber flags counted by kind, and what
// the approval leads to.
func OneLine(b Brief) string {
	sum := b.Summary
	parts := []string{"terrace " + string(b.Run.Code) + ": " + string(b.Run.Verb) + " " + ink.Verbatim(b.Target) +
		" (tier " + b.tier() + ")"}
	var counted []string
	for _, s := range countsIn(sum.Totals(), func(seam.ChangeKind) ink.Pen { return ink.Plain }) {
		if s.Text != " " {
			counted = append(counted, s.Text)
		}
	}
	if len(counted) > 0 {
		parts = append(parts, strings.Join(counted, " "))
	}
	amber := map[seam.FlagKind]int{}
	var amberKinds []seam.FlagKind
	for _, f := range sorted(sum.Flags) {
		switch f.Level {
		case seam.FlagLevelRed, seam.FlagLevelError:
			parts = append(parts, oneLineFlag(say(f, sum, b.name)))
		case seam.FlagLevelAmber:
			if amber[f.Kind] == 0 {
				amberKinds = append(amberKinds, f.Kind)
			}
			amber[f.Kind] += max(f.Count, 1)
		case seam.FlagLevelNote:
		}
	}
	if len(amberKinds) > 0 {
		counts := make([]string, len(amberKinds))
		for i, k := range amberKinds {
			counts[i] = strconv.Itoa(amber[k]) + " " + amberWord(k, amber[k])
		}
		parts = append(parts, flagMark(seam.FlagLevelAmber).Text+" "+strings.Join(counts, ", "))
	}
	return strings.Join(append(parts, b.leadsTo()), " · ")
}

// oneLineFlag is a red flag by name, as the one-line summary has it.
func oneLineFlag(f said) string {
	what := f.what
	if f.unitLeads() && f.unit != "" {
		what = f.unit + " " + what
	}
	for _, d := range f.detail {
		if d == "it holds data" {
			what += ", which holds data"
		}
	}
	return f.mark.Text + " " + what
}

// amberWord is what n amber flags of kind k are counted as.
func amberWord(k seam.FlagKind, n int) string {
	word := map[seam.FlagKind]string{seam.FlagKindReplace: "replace", seam.FlagKindDestroy: "destroy", seam.FlagKindDrift: "drift"}[k]
	if word == "" {
		word = string(k)
	}
	if n == 1 {
		return word
	}
	return word + "s"
}

// leadsTo is what the approval leads to: the delete sign-in, or the run's
// apply or destroy; or that nothing can approve it, its sign-in not set
// up.
func (b Brief) leadsTo() string {
	if b.SignInMissing {
		return "nothing can approve it: its delete sign-in wasn't set up when it started"
	}
	if b.needs() == seam.NeedClickAndSignin {
		return "then the delete sign-in"
	}
	if b.Run.Verb == config.VerbDestroy {
		return "then the destroy"
	}
	return "then the apply"
}

// Approved is what approve tells the agent once Claude Code's prompt
// passed it (5.4.3): the run goes on, or waits for the delete sign-in in
// the person's terminal, never the sign-in's link or code (decision 36).
// It calls the person "the user", the agent's own word (5.4.4).
func Approved(run seam.RunStarted, needs seam.Need) string {
	watch := seam.StepCommand(seam.StepKindWatch, run, "")
	if needs == seam.NeedClickAndSignin {
		return "approved; waiting for the delete sign-in in the user's terminal: " + watch
	}
	doing := "applying"
	if run.Verb == config.VerbDestroy {
		doing = "destroying"
	}
	return "approved; " + string(run.Code) + " is " + doing + ": " + watch
}
