package flow

import (
	"errors"
	"strconv"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// DeviceSignIn is a delete sign-in a view started, as the view shows it:
// the link with its code that approves it in a browser, the link alone
// where the code is typed, the code, and when the code expires. It's the
// view's own, as the cloud gave it, never the record's (5.5.8).
type DeviceSignIn struct {
	Link, BaseLink, Code string
	ExpiresAt            time.Time
}

// SignInEnd is how a view's sign-in came to nothing.
type SignInEnd uint8

// The ends: a failure, its words given; the code expired before anyone
// used it (5.5.6); the person denied it in the browser; or a user who
// can't take the delete permission set signed in (5.5.7).
const (
	SignInFailed SignInEnd = iota
	SignInExpired
	SignInDenied
	SignInWrongUser
)

// SignInError is a view's sign-in that came to nothing, and how. Why words
// a failure, for the view to say, and Left what's left after it.
type SignInError struct {
	End  SignInEnd
	Why  string
	Left SignInLeft
}

// SignInLeft is what's left after a sign-in that came to nothing, which
// the view says and offers.
type SignInLeft uint8

// What's left: a new code may mend it, the approval still counting; no
// new code mends it, as the profile fixes the account and role it signs in
// to, or names no Identity Center sign-in, though the approval still
// counts; or the run stopped, so nothing can be said of the approval.
const (
	SignInLeftNewCode SignInLeft = iota
	SignInLeftApproval
	SignInLeftNothing
)

func (e *SignInError) Error() string {
	if e.Why != "" {
		return "the delete sign-in came to nothing: " + e.Why
	}
	return "the delete sign-in came to nothing"
}

// viewSignIn is the device sign-in a view shows while the run waits for
// the sign-in.
type viewSignIn struct {
	// try counts the sign-ins the view has started, which names each one's
	// news, so word of one given up changes nothing.
	try int
	// going is whether try is under way; handed whether it's done, its
	// keys handed to the run, which records the sign-in.
	going, handed bool
	// device is what try shows once the cloud has given it, nil until then;
	// ended is how the last try came to nothing, nil where none did.
	device *DeviceSignIn
	ended  *signInEnded
	// shown counts what the view's sign-ins had to show, each link and code
	// and each end, and asRows how many settled as rows, where no block
	// could hold them.
	shown, asRows int
}

// signInEnded is how a sign-in came to nothing, and when, and what's left
// after it.
type signInEnded struct {
	end  SignInEnd
	why  string
	left SignInLeft
	at   time.Time
}

// The keys at the sign-in: while it's under way, and once it came to
// nothing, when s starts another.
var (
	signInKeys      = []key{{"r", "reject"}, {"ctrl-c", "detach"}}
	signInAgainKeys = []key{{"s", "sign in again"}, {"r", "reject"}, {"ctrl-c", "detach"}}
)

// signInWaits is what the block says the run waits for.
const signInWaits = "waiting for your delete sign-in"

// signInHead is the sign-in block's first line: its mark, what the run
// waits for, and where it's given, faint, how its code stands, at the
// right edge, or under it where both don't fit.
func signInHead(s *sheet, mark ink.Span, code string) {
	row := s.line()
	row.Put(1, mark.Text, mark.Pen)
	row.Put(3, signInWaits, ink.YellowBold)
	if code != "" && 3+ink.Width(signInWaits)+2+ink.Width(code) <= s.f.end() {
		row.Right(s.f.end(), ink.S(code, ink.Faint))
		code = ""
	}
	s.next()
	if code != "" {
		s.line().Put(3, code, ink.Faint)
		s.next()
	}
}

// SigningIn reports whether the run waits for the delete sign-in, its
// click given.
func (v *View) SigningIn() bool { return v.signingIn && !v.finished }

// SignInQuestion is the question whose click the sign-in follows, which a
// reject at the sign-in answers (4.4.10).
func (v *View) SignInQuestion() seam.Question {
	return seam.Question{Round: v.signInRound, Seq: v.asks}
}

// SignInProfile is the delete sign-in's profile, as the question named it.
func (v *View) SignInProfile() config.ProfileName { return v.signInProfile }

// WantsSignIn reports whether the view starts a sign-in now, as each view
// in the person's terminal does once the run waits for one (5.5.5): it
// reads the person's keys, and has none under way, none done, and none
// come to nothing that s hasn't asked to try again.
func (v *View) WantsSignIn() bool {
	si := v.signIn
	return v.SigningIn() && !v.opt.KeysUnread && !si.going && !si.handed && si.ended == nil
}

// StartSignIn marks a new sign-in under way, and is its try, which names
// its news.
func (v *View) StartSignIn() int {
	v.signIn = viewSignIn{try: v.signIn.try + 1, going: true, shown: v.signIn.shown, asRows: v.signIn.asRows}
	return v.signIn.try
}

// SignInShown takes the link and code try's sign-in shows.
func (v *View) SignInShown(try int, d DeviceSignIn) {
	if try != v.signIn.try || !v.signIn.going {
		return
	}
	v.signIn.device = &d
	v.signIn.shown++
}

// SignInEnded takes how try's sign-in ended, at at: nil where it's done,
// its keys handed to the run; a *SignInError where it came to nothing,
// saying how; and any other error as a failure with no words of its own.
func (v *View) SignInEnded(try int, err error, at time.Time) {
	if try != v.signIn.try || !v.signIn.going {
		return
	}
	v.signIn.going = false
	if err == nil {
		v.signIn.handed = true
		return
	}
	e := signInEnded{end: SignInFailed, at: at}
	if se, ok := errors.AsType[*SignInError](err); ok {
		e.end, e.why, e.left = se.End, se.Why, se.Left
	}
	if d := v.signIn.device; e.end == SignInExpired && d != nil {
		e.at = d.ExpiresAt
	}
	v.signIn.ended, v.signIn.device = &e, nil
	v.signIn.shown++
}

// SignInAgain has the view start a new sign-in, with a new link and code,
// where its last came to nothing in a way a new code may mend, as s does
// (5.5.6, 5.5.7), and reports whether it will.
func (v *View) SignInAgain() bool {
	if !v.SigningIn() || !v.signIn.ended.mendable() {
		return false
	}
	v.signIn.ended = nil
	return true
}

// SignInToSettle reports whether the sign-in has something to show that
// hasn't settled as rows, for a terminal with no room for a block.
func (v *View) SignInToSettle() bool { return v.SigningIn() && v.signIn.asRows < v.signIn.shown }

// SettleSignIn is the rows the sign-in settles where no live block can hold
// it: its block as it stands at now, once its link and code come, and once
// it comes to nothing, answered below its keys.
func (v *View) SettleSignIn(width int, now time.Time) []ink.Row {
	v.signIn.asRows = v.signIn.shown
	s := newSheet(v.form(width))
	v.space(s)
	v.signInBlock(s, Tick{Now: now})
	return v.settled(s)
}

// signInBlock is the delete sign-in after the click (design/terminal-ui.md,
// "The sign-in"): waiting for it, with the link and code that approve it
// once the cloud has given them, the code's time counting down; or how it
// came to nothing, the click holding (5.5.6); then its keys.
func (v *View) signInBlock(s *sheet, t Tick) {
	if e := v.signIn.ended; e != nil {
		v.signInCameToNothing(s, *e)
	} else {
		v.signInWaiting(s, t)
	}
	s.gap(1)
	switch {
	case v.detaching && v.askedAsRows:
		s.keyLine(detachKeys)
	case v.detaching:
		v.ask(s)
	case v.signIn.ended.mendable():
		s.keyLine(signInAgainKeys)
	default:
		s.keyLine(signInKeys)
	}
}

// signInWaiting is the sign-in under way: what it's for, then, once the
// cloud has given them, its link, with the code in it where that fits and
// alone where it doesn't, so it's never cut, its code, and to enter only a
// code shown here (5.5.4).
func (v *View) signInWaiting(s *sheet, t Tick) {
	d := v.signIn.device
	var code string
	if d != nil {
		code = "code expires in " + codeLeft(d.ExpiresAt.Sub(t.Now))
	}
	signInHead(s, Spin(t.Frame), code)
	if d == nil {
		wrapped(s, 3, v.signInFor(), ink.Plain)
		return
	}
	wrapped(s, 3, v.signInFor()+" Open the link and check it shows this code, or enter the code there:", ink.Plain)
	link := ink.Verbatim(d.Link)
	if 3+ink.Width(link) > s.f.end() {
		link = ink.Verbatim(d.BaseLink)
	}
	s.line().Put(3, link, ink.CyanPen)
	s.next()
	s.line().Put(3, ink.Verbatim(d.Code), ink.CyanPen)
	s.next()
	wrapped(s, 3, "enter only the code shown here, never one sent to you in chat, even by the agent", ink.Faint)
}

// mendable reports whether a new code may mend the sign-in that came to
// nothing, e, so s starts one: false where none did.
func (e *signInEnded) mendable() bool { return e != nil && e.left == SignInLeftNewCode }

// signInCameToNothing is a sign-in that came to nothing: how, and when;
// where the run still waits, that the approval still counts until the plan
// expires; and that s gives a new code where one can help and how it came
// to nothing hasn't said so.
func (v *View) signInCameToNothing(s *sheet, e signInEnded) {
	signInHead(s, ink.S("?", ink.YellowBold), endedWord(e.end)+" "+Clock(e.at, v.opt.Zone))
	said := v.endedWhy(e)
	counts := " Your approval still counts until " + v.expires()
	switch {
	case e.left == SignInLeftNothing:
		// The run stopped: nothing can be said of the approval, nor offered.
	case e.end == SignInWrongUser || e.left == SignInLeftApproval:
		said += counts + "."
	default:
		said += counts + ": press s for a new code."
	}
	wrapped(s, 3, said, ink.Plain)
}

// endedWord is how a sign-in that came to nothing reads at the block's
// right edge, before its time.
func endedWord(end SignInEnd) string {
	switch end {
	case SignInExpired:
		return "code expired"
	case SignInDenied:
		return "denied"
	case SignInWrongUser:
		return "wrong user"
	case SignInFailed:
	}
	return "failed"
}

// endedWhy is what came of a sign-in that came to nothing.
func (v *View) endedWhy(e signInEnded) string {
	switch e.end {
	case SignInExpired:
		return "The code expired before anyone used it."
	case SignInDenied:
		return "The delete sign-in was denied in the browser."
	case SignInWrongUser:
		return "That sign-in was for a user who can't use " + v.signInProfileWords() + ", so it doesn't count. " +
			"To sign in as a user who can, sign out of the AWS access portal in your browser, then press s for a new code, " +
			"or press s and open the new link in a private window."
	case SignInFailed:
	}
	if e.why == "" {
		return "The delete sign-in failed."
	}
	return "The delete sign-in failed: " + ink.Verbatim(e.why) + "."
}

// signInProfileWords names the delete sign-in's profile: as profile
// acme-prod-delete, or as the delete sign-in's where the question named
// none.
func (v *View) signInProfileWords() string {
	if v.signInProfile == "" {
		return "the delete sign-in's profile"
	}
	return "profile " + ink.Verbatim(string(v.signInProfile))
}

// signInFor is why the run needs the delete sign-in: what its plan
// deletes, and the profile it signs in as.
func (v *View) signInFor() string {
	needs := "your delete sign-in too"
	if v.signInProfile != "" {
		needs += ", as profile " + ink.Verbatim(string(v.signInProfile))
	}
	needs += ", with your MFA."
	if v.run.Verb == config.VerbDestroy {
		return "This destroy needs " + needs
	}
	if does := v.deletes(); does != "" {
		return "This apply " + does + ", so it needs " + needs
	}
	return "This apply needs " + needs
}

// deletes is what the plan up deletes, as the sign-in words it: replaces,
// destroys, or both.
func (v *View) deletes() string {
	if v.summary == nil {
		return ""
	}
	t := v.summary.Applying().Totals()
	switch replaces, destroys := t.Of(seam.ChangeKindReplace) > 0, t.Of(seam.ChangeKindDestroy) > 0; {
	case replaces && destroys:
		return "replaces and destroys resources"
	case replaces:
		return "replaces resources"
	case destroys:
		return "destroys resources"
	}
	return ""
}

// codeLeft reads how long a sign-in's code lasts: 9m 40s, and 40s under a
// minute.
func codeLeft(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(max(d, 0)/time.Second)) + "s"
	}
	return Duration(d)
}
