package flow

import (
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// Answer is a person's answer at a question, by the key that gave it.
type Answer uint8

// The answers a question's keys give: none, the approval or the offer
// taken, a rejection, or the offer left standing as the command ends.
const (
	AnswerNone Answer = iota
	AnswerApprove
	AnswerReject
	AnswerLeave
)

// asking reports whether the view puts the run's question now: the run
// waits on it, and the view reads the person's keys.
func (v *View) asking() bool { return v.question != nil && !v.finished && !v.opt.KeysUnread }

// Asking reports whether the run's question is up, to be answered with
// the view's keys.
func (v *View) Asking() bool { return v.asking() }

// Question is the question up now, as the record names it, false where
// none is.
func (v *View) Question() (seam.Question, bool) {
	if v.question == nil {
		return seam.Question{}, false
	}
	return seam.Question{Round: v.question.Round, Seq: v.asks}, true
}

// Asks is how many questions the run has put: each new one is drawn
// afresh, and keys typed before it are thrown away.
func (v *View) Asks() int { return v.asks }

// offer reports whether the question is a plan's offer to apply its own
// saved plan (decision 34), which stands until it's taken: a later round's
// question, once it is, is an approval, as an apply's is.
func (v *View) offer() bool { return v.run.Verb == config.VerbPlan && !v.taken }

// questionWords is the question as it's put, one plain sentence (decision
// 70.2): what it destroys, then what it applies, and where. A destroy's
// says what it destroys, and where.
func (v *View) questionWords() string { return strings.Join(v.questionParts(), " ") }

// questionParts are the question's sentence in the parts a line keeps
// whole where they fit: what it destroys, what it applies, and where.
func (v *View) questionParts() []string {
	sum := v.summary
	if sum == nil {
		return []string{"Apply " + string(v.run.Code), "to " + v.target(v.run.Target) + "?"}
	}
	applying := sum.Applying()
	n := 0
	for _, u := range applying.Units {
		n += len(u.Changes)
	}
	where := "across " + Plural(len(applying.Units), "unit", "units")
	if len(applying.Units) == 1 {
		where = "to " + v.name(applying.Units[0].Unit)
	}
	if v.run.Verb == config.VerbDestroy {
		return []string{"Destroy " + Plural(n, "resource", "resources"), where + "?"}
	}
	first := "Nothing will be destroyed."
	if gone := len(applying.Deletions()); gone > 0 {
		first = Plural(gone, "resource", "resources") + " will be destroyed."
	}
	what := Plural(n, "change", "changes")
	if n == 0 {
		what = "the output changes"
	}
	return []string{first, "Apply " + what, where + "?"}
}

// questionKeys are the question's keys: the offer's a and q, or the
// approval's a and r. A run that needs the delete sign-in says so on its a,
// and one whose delete sign-in wasn't set up as it started has no a at all
// (5.1.6).
func (v *View) questionKeys() []key {
	q := v.question
	var keys []key
	if !q.SignInMissing {
		does := "approve"
		if v.offer() {
			does = "apply"
		}
		if q.Needs == seam.NeedClickAndSignin {
			does += ", then your delete sign-in"
		}
		keys = append(keys, key{"a", does})
	}
	if v.offer() {
		return append(keys, key{"q", "not now"})
	}
	return append(keys, key{"r", "reject"})
}

// AnswerOf is the answer key k gives at the question up, AnswerNone for a
// key that answers nothing: Enter among them, as there's no default
// (decision 38).
func (v *View) AnswerOf(r rune) Answer {
	if v.question == nil {
		return AnswerNone
	}
	for _, k := range v.questionKeys() {
		if k.key != string(r) {
			continue
		}
		switch r {
		case 'a':
			return AnswerApprove
		case 'r':
			return AnswerReject
		case 'q':
			return AnswerLeave
		}
	}
	return AnswerNone
}

// questionBlock lays out the question up: its sentence, yellow bold, and
// its keys on the same line where they fit, else on the line under it;
// where the sign-in it needs wasn't set up as the run started, that and
// where to set it up; where another run holds the units its offer would
// apply, that; and the Ctrl-C question in its keys' place.
func (v *View) questionBlock(s *sheet) {
	words := v.questionWords()
	keys := keySpans(v.questionKeys())
	if !v.detaching && 1+ink.Width(words)+3+ink.SpansWidth(keys) <= s.f.end() {
		s.line().Run(1, append([]ink.Span{ink.S(words, ink.YellowBold), ink.S("   ", ink.Plain)}, keys...)...)
		s.next()
	} else {
		sentence(s, 1, v.questionParts(), ink.YellowBold)
		keys = nil
	}
	if v.question.SignInMissing {
		wrapped(s, 1, "it needs a delete sign-in, and none was set up when it started, so it can't be approved", ink.YellowPen)
		s.line().Put(3, "to see how to set one up, then plan again:", ink.Faint)
		s.next()
		s.line().Put(5, accountsCommand, ink.CyanPen)
		s.next()
	}
	if v.heldBy != "" {
		wrapped(s, 1, "run "+string(v.heldBy)+" is using some of these units: press a again once it's finished", ink.YellowPen)
	}
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	case keys == nil:
		s.keyLine(v.questionKeys())
	}
}

// accountsCommand is where a person sees how to set the delete sign-in up.
const accountsCommand = "terrace accounts"

// HeldBy says, under the question up, that run code holds the units its
// offer would apply, so taking it waits until that run is done (4.2.5).
func (v *View) HeldBy(code seam.Code) { v.heldBy = code }

// AskQuestion is the rows the question settles where no live block can
// hold it: a terminal too narrow, too short or too dumb for one prints it
// once with its keys, and it's answered below them.
func (v *View) AskQuestion(width int) []ink.Row {
	v.questionAsRows = v.asks
	s := newSheet(v.form(width))
	v.space(s)
	v.questionBlock(s)
	return v.settled(s)
}

// QuestionAsked reports whether the question up has settled as rows.
func (v *View) QuestionAsked() bool { return v.questionAsRows == v.asks }

// answered writes a question, its parts, with its answer: the question
// bold, the answer faint two spaces after it, or on the line under it
// where it doesn't fit.
func answered(s *sheet, parts []string, answer string) {
	question := strings.Join(parts, " ")
	if 1+ink.Width(question)+2+ink.Width(answer) <= s.f.end() {
		s.line().Run(1, ink.S(question, ink.Bold), ink.S("  ", ink.Plain), ink.S(answer, ink.Faint))
		s.next()
		return
	}
	sentence(s, 1, parts, ink.Bold)
	s.line().Put(1, answer, ink.Faint)
	s.next()
}

// answerWord is how an answer reads beside its question.
func answerWord(a seam.Answer) string {
	switch a {
	case seam.AnswerApproved:
		return "approved"
	case seam.AnswerRejected:
		return "rejected"
	case seam.AnswerExpired:
	}
	return "expired"
}

// takeAnswer takes the answer to the question up, given anywhere: in this
// view, another, terrace approve, or Claude Code's prompt, or the plan's
// expiry, alike (5.2.3). An approval settles the question with its answer
// beside it, then goes on to wait for the sign-in where the question needs
// it; any other answer ends the run, whose close takes the question's
// place. A question settled as rows has its answer settle below its keys.
// A reject at the sign-in ends the wait: the run's close says it was
// rejected (4.4.10).
func (v *View) takeAnswer(s *sheet, ev seam.Answered, at time.Time) {
	q := v.question
	v.question, v.heldBy = nil, ""
	if ev.Answer == seam.AnswerExpired {
		v.lapsed = seam.LapseFacts{Approved: q == nil, AwaitingSignIn: v.signingIn}
	}
	if q == nil {
		v.signingIn = v.signingIn && ev.Answer != seam.AnswerRejected
		return
	}
	answer := answerWord(ev.Answer) + " " + v.byAt(at, ev.By)
	switch {
	case v.questionAsRows == v.asks:
		v.space(s)
		s.line().Put(1, answer, ink.Faint)
		s.next()
	case ev.Answer == seam.AnswerApproved:
		v.space(s)
		answered(s, v.questionPartsOf(q), answer)
	}
	if ev.Answer != seam.AnswerApproved {
		return
	}
	s.gap(1)
	v.taken = v.taken || v.offer()
	if q.Needs == seam.NeedClickAndSignin {
		v.signingIn, v.signInRound, v.signInProfile = true, q.Round, q.SignIn
		v.signIn = viewSignIn{try: v.signIn.try}
		return
	}
	v.approvedHere(s, q.Round)
}

// questionPartsOf is question q as it was put, in its parts.
func (v *View) questionPartsOf(q *seam.ApprovalWaiting) []string {
	was := v.question
	v.question = q
	defer func() { v.question = was }()
	return v.questionParts()
}

// sentence lays a sentence's parts out from column x in pen, parted by a
// space, each kept whole on a line where it fits one.
func sentence(s *sheet, x int, parts []string, pen ink.Pen) {
	facts := make([]fact, len(parts))
	for i, p := range parts {
		facts[i] = fact{before: ink.S(" ", pen), spans: []ink.Span{ink.S(p, pen)}}
	}
	s.lay(x, x, s.f.end(), s.f.end(), facts)
}

// signedIn settles the delete sign-in done: the block's place takes one
// line, the time and the sign-in's user.
func (v *View) signedIn(s *sheet, user string, at time.Time) {
	v.signingIn = false
	v.space(s)
	s.line().Put(1, markApplied.Text, markApplied.Pen)
	s.groups(3, []group{{ink.S("delete sign-in "+Clock(at, v.opt.Zone), ink.Plain)}, {ink.S("as profile "+ink.Verbatim(user), ink.Plain)}})
	s.gap(1)
	v.approvedHere(s, v.signInRound)
}

// approvedHere ends approve's view once the question of the round it
// opened at is approved and needs no more of the person: then next, how
// to watch the apply, which a plan's offer taken is too (4.4.11). An
// earlier round's approval, replayed, ends nothing.
func (v *View) approvedHere(s *sheet, round int) {
	if !v.opt.Approving || round != v.opt.From {
		return
	}
	v.finished, v.approved = true, true
	verb := string(v.run.Verb)
	if v.offerTaken() {
		verb = string(config.VerbApply)
	}
	writeSteps(s, []step{{"watch the " + verb, seam.StepCommand(seam.StepKindWatch, v.run, "")}})
}

// Approved reports whether approve's view ended on the approval it asked
// for, the run going on.
func (v *View) Approved() bool { return v.approved }

// offerTaken reports whether the run is a plan whose offer was taken,
// which applies as an apply does.
func (v *View) offerTaken() bool { return v.run.Verb == config.VerbPlan && v.taken }

// expires is when the plan up expires, as a clock time, with its day where
// it isn't the day the plan was planned.
func (v *View) expires() string {
	planned := v.expiresAt
	if v.summary != nil {
		planned = v.summary.PlannedAt
	}
	return ClockOn(v.expiresAt, planned, v.opt.Zone)
}

// waitsFor is what the run waits on a person for now: the approval, the
// approval and the delete sign-in, or the delete sign-in alone, after the
// approval.
func (v *View) waitsFor() string {
	if v.signingIn {
		return "your delete sign-in"
	}
	return NeedWords(v.need)
}

// waitsLine is the line saying what the run waits for and when its plan
// expires, that a plan can still be applied until then, or that nothing
// can approve it, its delete sign-in not set up as it started, with when
// the person stopped watching where they did, faint, wrapping as whole
// groups; then where to answer it, or to see how to set a delete sign-in
// up, and where an approval's, to reject it: a plan held for later has no
// reject.
func (v *View) waitsLine(s *sheet, detached *time.Time) {
	code := string(v.run.Code)
	watch := seam.StepCommand(seam.StepKindWatch, v.run, "")
	expires := v.expires()
	waits, steps := code+" waits for "+v.waitsFor(), []step{{"see the plan and approve it", watch}}
	groups := []group{{ink.S("plan expires "+expires, ink.Faint)}}
	switch {
	case v.signingIn:
		steps = []step{{"give the delete sign-in there", watch}}
	case v.question != nil && v.question.SignInMissing:
		waits = code + " can't be approved: its delete sign-in wasn't set up when it started"
		steps = []step{{"see how to set up a delete sign-in, then plan again", accountsCommand}}
		if !v.offer() {
			steps = append(steps, step{"see the plan and reject it", watch})
		}
	case v.offer():
		waits, steps, groups = code+"'s plan can still be applied until "+expires, []step{{"apply it later", watch}}, nil
	}
	groups = append([]group{{ink.S(waits, ink.Faint)}}, groups...)
	if detached != nil {
		groups = append(groups, group{ink.S("you stopped watching at "+Clock(*detached, v.opt.Zone), ink.Faint)})
	}
	s.groups(1, groups)
	writeSteps(s, steps)
}

// Leave is the rows that settle as the person leaves a plan's offer
// standing: in the offer's place, what it waits for and where to take it
// (4.7.7).
func (v *View) Leave(width int) []ink.Row {
	s := newSheet(v.form(width))
	v.space(s)
	v.waitsLine(s, nil)
	v.question = nil
	return v.settled(s)
}
