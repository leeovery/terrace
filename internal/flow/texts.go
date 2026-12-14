package flow

import (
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
// plan's, which can still be applied; whether it can't be approved, as no
// delete sign-in was set up when the run started (5.1.6); how the
// summary's question was answered, and when; and where the run stands.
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
	// Answer is the answer to the summary's question, empty where none
	// landed; AnsweredAt is when, an expiry's the plan's expiry.
	Answer     seam.Answer
	AnsweredAt time.Time
	State      seam.State
	// Held is the apply profile the run's approval is held for, whose
	// login is logged out; empty where it isn't held.
	Held config.ProfileName
	// Applies is whether the run applies: an apply or a destroy, or a plan
	// whose plan was taken to apply.
	Applies bool
	// EndedAt is when the run ended, zero while it hasn't; Lapse, once it
	// expired, how far its round had come.
	EndedAt time.Time
	Lapse   seam.Lapse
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
	lines = append(lines, strings.Join(b.when(), " · "))
	if flags := sorted(sum.Flags); len(flags) > 0 {
		lines = append(lines, "")
		for _, f := range flags {
			lines = append(lines, compactFlag(say(f, sum, b.name, everyFlag)))
		}
	}
	lines = append(lines, "")
	if totals := totalWords(sum.Totals()); totals != "" {
		lines = append(lines, totals)
	}
	lines = append(append(lines, b.unitsChanging(), ""), b.ending()...)
	return strings.Join(lines, "\n") + "\n"
}

// when is the compact summary's line of times: when the run planned; then,
// while its question stands, when the plan expires and what approving it
// needs, or that it can't be approved; once it's approved, when, and what
// the run waits on the person for, until when; and once it has ended, how
// and when.
func (b Brief) when() []string {
	sum := b.Summary
	when := []string{"planned " + Clock(sum.PlannedAt, b.zone())}
	if b.Standing {
		when = append(when, b.expires()...)
		if b.SignInMissing {
			return append(when, "can't be approved: no delete sign-in was set up")
		}
		if needs := b.needs(); needs != seam.NeedNone && needs != "" {
			when = append(when, "needs "+NeedWords(needs))
		}
		return when
	}
	if b.Answer == seam.AnswerApproved {
		when = append(when, "approved "+Clock(b.AnsweredAt, b.zone()))
	}
	switch {
	case b.State.Ended():
		return append(when, b.ended()...)
	case b.Held != "":
		return append(append(when, "apply login logged out"), b.expires()...)
	case b.State == seam.StateSigningIn:
		return append(append(when, "waiting for your delete sign-in"), b.expires()...)
	}
	return when
}

// expires is when the summary's plan expires, where it does.
func (b Brief) expires() []string {
	if b.Summary.ExpiresAt.IsZero() {
		return nil
	}
	return []string{"plan expires " + ClockOn(b.Summary.ExpiresAt, b.Summary.PlannedAt, b.zone())}
}

// ended is how and when the run ended, as its close words it: a run done
// by what it did, but a plan, which the line already says; an expired one
// with how far its round had come; any other by its end.
func (b Brief) ended() []string {
	at := ClockOn(b.EndedAt, b.Summary.PlannedAt, b.zone())
	switch b.State {
	case seam.StateDone:
		if word := DoneWord(b.Run.Verb, b.Applies); word != "planned" {
			return []string{word + " " + at}
		}
		return nil
	case seam.StateExpired:
		return Expired(at, b.Lapse)
	case seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StatePlanning, seam.StatePlanned,
		seam.StateWaiting, seam.StateSigningIn, seam.StateApplying, seam.StateDestroying, seam.StateCancelling:
	}
	return []string{string(b.State) + " " + at}
}

// unitsChanging is how many of the plan's units will change, and how many
// won't, where any won't; once the run has ended, its plan's counts, in no
// tense, as what it did is said above them.
func (b Brief) unitsChanging() string {
	changing, unchanged := len(b.Summary.Units), len(b.Summary.Unchanged)
	if b.State.Ended() {
		line := "its plan: " + Plural(changing, "unit", "units") + " to change"
		if changing == 0 {
			line = "its plan: no units to change"
		}
		if unchanged > 0 {
			line += ", " + strconv.Itoa(unchanged) + " unchanged"
		}
		return line
	}
	line := Plural(changing, "unit", "units") + " will change"
	if changing == 0 {
		line = "no units will change"
	}
	if unchanged > 0 {
		line += ", " + strconv.Itoa(unchanged) + " won't"
	}
	return line
}

// ending is where the compact summary sends the reader: to approve the
// question that stands, or apply the plan, in watch; where it can't be
// approved, to see how to set a delete sign-in up, then plan again; to
// watch, where the run waits on the person, approved; and else, to see the
// run in full.
func (b Brief) ending() []string {
	watch := seam.StepCommand(seam.StepKindWatch, b.Run, "")
	switch {
	case b.Held != "":
		return []string{"log in to profile " + ink.Verbatim(string(b.Held)) + ", then watch it go on:", watch}
	case b.State == seam.StateSigningIn:
		return []string{"to give your delete sign-in:", watch}
	case !b.Standing:
		return []string{"to see the run in full:", seam.StepCommand(seam.StepKindShow, b.Run, "")}
	case b.SignInMissing:
		return []string{"to see how to set one up, then plan again:", accountsCommand}
	case b.Offer:
		return []string{"to see the plan and apply it:", watch}
	}
	return []string{"to see the plan and approve it:", watch}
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

// totalWords are the plan's counts as the status row and OpenTofu's plan
// word them: 17 to add, 20 to change.
func totalWords(t seam.Totals) string {
	var b strings.Builder
	for _, s := range toWords(t) {
		b.WriteString(s.Text)
	}
	return b.String()
}

// OneLine is the one-line summary, the hook's reason inside Claude Code's
// prompt for terrace approve (7.7.4, decision 86): the code, verb, target
// and tier, each red flag by name, the amber flags counted by what they
// do, and what Yes does, as the question's own sentence says it.
func OneLine(b Brief) string {
	sum := b.Summary
	parts := []string{"terrace " + string(b.Run.Code) + ": " + string(b.Run.Verb) + " " + ink.Verbatim(b.Target) +
		" (tier " + b.tier() + ")"}
	amber := map[seam.FlagKind]int{}
	var amberKinds []seam.FlagKind
	redDeletes := false
	for _, f := range sorted(sum.Flags) {
		switch f.Level {
		case seam.FlagLevelRed, seam.FlagLevelError:
			parts = append(parts, oneLineFlag(say(f, sum, b.name, namedInOneLine)))
			redDeletes = redDeletes || f.Level == seam.FlagLevelRed && deletes(f.Kind)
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
			noun := "resource"
			if redDeletes && deletes(k) {
				noun = "other resource"
			}
			counts[i] = amberWords(k, Plural(amber[k], noun, noun+"s"))
		}
		parts = append(parts, flagMark(seam.FlagLevelAmber).Text+" "+strings.Join(counts, ", "))
	}
	return strings.Join(append(parts, b.yes()), " · ")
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

// deletes reports whether a flag of kind k destroys a resource, as a
// replace does too.
func deletes(k seam.FlagKind) bool { return k == seam.FlagKindReplace || k == seam.FlagKindDestroy }

// amberWords are amber flags of kind k, verb first, on the resources
// they count: destroys 2 resources. The one-line summary counts "other"
// resources where a red flag in the line already deletes one.
func amberWords(k seam.FlagKind, resources string) string {
	switch k {
	case seam.FlagKindReplace:
		return "replaces " + resources
	case seam.FlagKindDestroy:
		return "destroys " + resources
	case seam.FlagKindDrift:
		return "reverts " + resources + " changed outside OpenTofu"
	case seam.FlagKindImport, seam.FlagKindMove, seam.FlagKindForget, seam.FlagKindNextRound, seam.FlagKindMocked, seam.FlagKindError:
	}
	return string(k) + " " + resources
}

// yes is what a Yes on Claude Code's prompt does, as the question's
// sentence says it: what it applies or destroys, and where; what the apply
// destroys; and the delete sign-in the run then waits for, in the user's
// terminal. Where the run can't be approved, it says so instead.
func (b Brief) yes() string {
	if b.SignInMissing {
		return "it can't be approved: no delete sign-in was set up when it started"
	}
	applying := b.Summary.Applying()
	n := 0
	for _, u := range applying.Units {
		n += len(u.Changes)
	}
	var parts []string
	if b.Run.Verb == config.VerbDestroy {
		parts = append(parts, "Yes destroys "+Plural(n, "resource", "resources")+b.where(applying, "in"))
	} else {
		what := Plural(n, "change", "changes")
		if n == 0 {
			what = "the output changes"
		}
		parts = append(parts, "Yes applies "+what+b.where(applying, "to"))
		if gone := len(applying.Deletions()); gone > 0 {
			parts = append(parts, Plural(gone, "resource", "resources")+" will be destroyed")
		}
	}
	if b.needs() == seam.NeedClickAndSignin {
		parts = append(parts, "then your delete sign-in, in "+seam.StepCommand(seam.StepKindWatch, b.Run, ""))
	}
	return strings.Join(parts, "; ")
}

// where is where a Yes acts on the units of s, after a space: across
// them, or in one, named after the word one takes; nothing where it acts
// on none, as for output changes alone.
func (b Brief) where(s seam.Summary, one string) string {
	switch len(s.Units) {
	case 0:
		return ""
	case 1:
		return " " + one + " " + b.name(s.Units[0].Unit)
	}
	return " across " + Plural(len(s.Units), "unit", "units")
}

// Approved is what approve tells the agent once Claude Code's prompt
// passed it (5.4.3): the run goes on to its apply or destroy, or waits for
// the user's delete sign-in in their own terminal, never the sign-in's
// link or code (decision 36). It calls the person "the user", the agent's
// own word (5.4.4).
func Approved(run seam.RunStarted, needs seam.Need) string {
	watch := seam.StepCommand(seam.StepKindWatch, run, "")
	if needs == seam.NeedClickAndSignin {
		return "approved; " + string(run.Code) + " now waits for the user's delete sign-in, which they give in their own terminal: " + watch
	}
	does := "apply"
	if run.Verb == config.VerbDestroy {
		does = "destroy"
	}
	return "approved; " + string(run.Code) + " goes on to " + does + ": " + watch
}

// everyFlag reports that the compact summary prints flag f: it prints them
// all.
func everyFlag(seam.Flag) bool { return true }

// namedInOneLine reports whether the one-line summary prints flag f by
// name: a red flag or an error, the amber ones only counted.
func namedInOneLine(f seam.Flag) bool {
	return f.Level == seam.FlagLevelRed || f.Level == seam.FlagLevelError
}
