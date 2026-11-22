package flow

import (
	"strconv"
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

// questionWords is the question as it's put: the offer, a destroy's, a
// later round's, or an apply's.
func (v *View) questionWords() string {
	code, target := string(v.run.Code), v.target(v.run.Target)
	switch {
	case v.offer():
		return "Apply " + code + "'s plan to " + target + "?"
	case v.run.Verb == config.VerbDestroy:
		return "Destroy " + target + " with " + code + "?"
	case v.question != nil && v.question.Round > 1:
		return "Apply round " + strconv.Itoa(v.question.Round) + " of " + code + " to " + target + "?"
	}
	return "Apply " + code + " to " + target + "?"
}

// questionKeys are the question's keys: the offer's a and q, or the
// approval's a, r and d, which opens the drill-down once it's built and
// does nothing until then. A run that needs the sign-in says so on its a,
// and one whose sign-in wasn't set up as it started has no a at all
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
			does += ", then sign in"
		}
		keys = append(keys, key{"a", does})
	}
	if v.offer() {
		return append(keys, key{"q", "done"})
	}
	return append(keys, key{"r", "reject"}, key{"d", "details"})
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

// questionBlock lays out the question up: bold, then where the sign-in it
// needs wasn't set up as the run started, that and where to set it up;
// where another run holds the units its offer would apply, that; then its
// keys, or the Ctrl-C question in their place.
func (v *View) questionBlock(s *sheet) {
	for _, line := range ink.Wrap(v.questionWords(), s.f.end()-1) {
		s.line().Put(1, line, ink.Bold)
		s.next()
	}
	if v.question.SignInMissing {
		wrapped(s, 1, "it needs the delete sign-in, which wasn't set up when it started, so nothing can approve it", ink.YellowPen)
		s.line().Put(3, "to set it up, then plan again:", ink.Faint)
		s.next()
		s.line().Put(5, accountsCommand, ink.CyanPen)
		s.next()
	}
	if v.heldBy != "" {
		wrapped(s, 1, string(v.heldBy)+" holds these units: try again once it's done", ink.YellowPen)
	}
	v.questionFoot(s)
}

// accountsCommand is where a person sees how to set the delete sign-in up.
const accountsCommand = "terrace accounts"

// HeldBy says, under the question up, that run code holds the units its
// offer would apply, so taking it waits until that run is done (4.2.5).
func (v *View) HeldBy(code seam.Code) { v.heldBy = code }

func (v *View) questionFoot(s *sheet) {
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	default:
		s.keyLine(v.questionKeys())
	}
}

// AskQuestion is the rows the question settles where no live block can
// hold it: a terminal too narrow, too short or too dumb for one prints it
// once with its keys, and it's answered below them.
func (v *View) AskQuestion(width int) []ink.Row {
	v.questionAsRows = v.asks
	s := newSheet(v.form(width))
	if !v.blankAbove {
		s.gap(1)
	}
	v.questionBlock(s)
	return v.settled(s)
}

// QuestionAsked reports whether the question up has settled as rows.
func (v *View) QuestionAsked() bool { return v.questionAsRows == v.asks }

// answered settles a question's answer: the question stays, the answer
// faint two spaces after it, or on the line under it where it doesn't
// fit; where the question settled as rows, the answer alone, below its
// keys. A blank row follows.
func (v *View) answered(s *sheet, question, answer string, asRows bool) {
	if !v.blankAbove {
		s.gap(1)
	}
	switch {
	case asRows:
		s.line().Put(1, answer, ink.Faint)
	case 1+ink.Width(question)+2+ink.Width(answer) <= s.f.end():
		s.line().Run(1, ink.S(question, ink.Bold), ink.S("  ", ink.Plain), ink.S(answer, ink.Faint))
	default:
		s.line().Put(1, question, ink.Bold)
		s.next()
		s.line().Put(1, answer, ink.Faint)
	}
	s.next()
	s.gap(1)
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

// takeAnswer settles the answer to the question up, given anywhere: in
// this view, another, terrace approve, or Claude Code's prompt, or the
// plan's expiry, alike (5.2.3). An approval of a question that needs the
// sign-in goes on to wait for it.
func (v *View) takeAnswer(s *sheet, ev seam.Answered, at time.Time) {
	q := v.question
	v.question, v.heldBy = nil, ""
	if q == nil {
		return
	}
	v.answered(s, v.questionWordsOf(q), answerWord(ev.Answer)+" "+Clock(at, v.opt.Zone), v.questionAsRows == v.asks)
	if ev.Answer != seam.AnswerApproved {
		return
	}
	v.asked, v.taken = true, v.taken || v.offer()
	if q.Needs == seam.NeedClickAndSignin {
		v.signingIn, v.signInRound = true, q.Round
		return
	}
	v.approvedHere(s, q.Round)
}

// questionWordsOf is question q as it was put.
func (v *View) questionWordsOf(q *seam.ApprovalWaiting) string {
	was := v.question
	v.question = q
	defer func() { v.question = was }()
	return v.questionWords()
}

// signedIn settles the delete sign-in done: the block's place takes one
// line, the time and the sign-in's user.
func (v *View) signedIn(s *sheet, user string, at time.Time) {
	v.signingIn = false
	if !v.blankAbove {
		s.gap(1)
	}
	s.line().Put(1, markApplied.Text, markApplied.Pen)
	s.groups(3, []group{{ink.S("signed in "+Clock(at, v.opt.Zone), ink.Plain)}, {ink.S(ink.Verbatim(user), ink.Plain)}})
	v.approvedHere(s, v.signInRound)
}

// approvedHere ends approve's view once the question of the round it
// opened at is approved and needs no more of the person: then next, how
// to follow the apply, which a plan's offer taken is too (4.4.11). An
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
	writeSteps(s, []step{{"follow the " + verb, seam.StepCommand(seam.StepKindWatch, v.run, "")}})
}

// Approved reports whether approve's view ended on the approval it asked
// for, the run going on.
func (v *View) Approved() bool { return v.approved }

// signInBlock is the step after the click on a run that needs the delete
// sign-in: what the run waits for now, and the key that leaves it.
func (v *View) signInBlock(s *sheet, t Tick) {
	row := s.line()
	sp := spin(t.Frame)
	row.Put(1, sp.Text, sp.Pen)
	row.Put(3, "waiting for your sign-in", ink.YellowBold)
	s.next()
	s.gap(1)
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	default:
		s.keyLine(signInKeys)
	}
}

// signInKeys are the keys while the run waits for the sign-in.
var signInKeys = []key{{"ctrl-c", "detach"}}

// waitsFor is what the run waits on a person for now: the click, the click
// and the sign-in, or the sign-in alone, after the click.
func (v *View) waitsFor() string {
	if v.signingIn {
		return "your sign-in"
	}
	return NeedWords(v.need)
}

// waitsLine is the line saying what the run waits for and until when,
// that a plan's offer stands, or that nothing can approve it, its sign-in
// not set up as it started, with when the person detached where they did,
// faint, wrapping as whole groups; then where to answer it, or to see how
// to set the sign-in up, and where an approval's, to reject it: an offer
// has no reject.
func (v *View) waitsLine(s *sheet, detached *time.Time) {
	code := string(v.run.Code)
	watch := seam.StepCommand(seam.StepKindWatch, v.run, "")
	waits, steps := code+" waits for "+v.waitsFor(), []step{{"to see it in full, and approve it there", watch}}
	switch {
	case v.signingIn:
		steps = []step{{"to sign in there", watch}}
	case v.question != nil && v.question.SignInMissing:
		waits = code + " can't be approved: its delete sign-in wasn't set up when it started"
		steps = []step{{"to see how to set it up, then plan again", accountsCommand}}
		if !v.offer() {
			steps = append(steps, step{"to see it in full, and reject it there", watch})
		}
	case v.offer():
		waits, steps = code+"'s offer to apply its plan stands", []step{{"to see it in full, and apply it there", watch}}
	}
	groups := []group{{ink.S(waits, ink.Faint)}, {ink.S("expires "+Clock(v.expiresAt, v.opt.Zone), ink.Faint)}}
	if detached != nil {
		groups = append(groups, group{ink.S("detached "+Clock(*detached, v.opt.Zone), ink.Faint)})
	}
	s.groups(1, groups)
	writeSteps(s, steps)
}

// detachWaiting is the rows that settle as the person detaches from a run
// that waits on them: the question stays, answered by nothing, where the
// block held it, then what the run waits for, and where to approve it
// (decision 40).
func (v *View) detachWaiting(s *sheet, at *time.Time) {
	if !v.blankAbove {
		s.gap(1)
	}
	if v.question != nil && v.questionAsRows != v.asks {
		for _, line := range ink.Wrap(v.questionWords(), s.f.end()-1) {
			s.line().Put(1, line, ink.Bold)
			s.next()
		}
		s.gap(1)
	}
	v.waitsLine(s, at)
}

// Leave is the rows that settle as the person leaves a plan's offer
// standing: the offer stays, answered by nothing, then what it waits for
// and where to take it (4.7.7).
func (v *View) Leave(width int) []ink.Row {
	s := newSheet(v.form(width))
	v.detachWaiting(s, nil)
	v.question = nil
	return v.settled(s)
}

// cancelled settles a cancel landing at at: on a question up, as its
// answer; where the person cancelled at Ctrl-C's question, as that one's.
func (v *View) cancelled(s *sheet, at time.Time) {
	answer := "cancelled " + Clock(at, v.opt.Zone)
	switch {
	case v.question != nil:
		v.answered(s, v.questionWords(), answer, v.questionAsRows == v.asks)
		v.question, v.heldBy = nil, ""
	case v.cancelAsked:
		v.answered(s, v.detachQuestion(), answer, v.askedAsRows)
	}
	v.cancelAsked, v.signingIn = false, false
}
