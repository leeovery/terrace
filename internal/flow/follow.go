package flow

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// Event is what a view following a run is given: an entry of the run's
// record, word that it has caught up with every entry the record held
// when it began, or the error that stopped the record being read.
type Event struct {
	Entry    seam.Entry
	CaughtUp bool
	Err      error
}

// Ending is how a view of a run ended.
type Ending uint8

// The endings: the run's close settled; the run waits on a person this
// view can't ask; the person detached, or a hangup or terminate signal
// did; the person left a plan's offer standing; approve's view ended on
// the approval it asked for, the run going on; or the record's events
// stopped coming.
const (
	EndClosed Ending = iota
	EndWaits
	EndDetached
	EndLeft
	EndApproved
	EndGone
)

// HeldError is an answer that can't be acted on now: another run, By,
// holds the units a plan's offer would apply (4.2.5). The offer stands.
type HeldError struct {
	By seam.Code
}

func (e *HeldError) Error() string { return "run " + string(e.By) + " holds the offer's units" }

// Keyboard is the person's terminal as a view reads it: the keys typed,
// and Ctrl-Z, which Suspend answers. Its zero value reads nothing, as where
// stdin is no terminal.
type Keyboard struct {
	Keys  <-chan terminal.Key
	Stops <-chan os.Signal
	// Suspend puts the terminal back, stops the process until it's
	// continued, then sets the terminal to take keys again. It's
	// terminal.ErrHungUp where the terminal hung up meanwhile.
	Suspend func() error
	// Fence throws away every key typed before the question just drawn
	// could be seen, read or not; nil where keys aren't read.
	Fence func() error
	// Back sets the terminal again where the process is back in its
	// foreground and it isn't set, as after it was continued in the
	// background, or started there, and reports whether it did; nil where
	// the view sets nothing. A view asks at every spinner frame.
	Back func() (bool, error)
}

// back is Back's answer, false where there's no Back.
func (kb Keyboard) back() (bool, error) {
	if kb.Back == nil {
		return false, nil
	}
	return kb.Back()
}

// Follower draws a run as it happens: every row settled so far, then, once
// caught up, the live block, redrawn on every event and every spinner
// frame, until the run closes, waits on a person, or the person detaches.
type Follower struct {
	View *View
	Out  Output
	// Screen is the terminal's size now, read again at every draw.
	Screen   func() Screen
	Now      func() time.Time
	Keyboard Keyboard
	// Cancel lands a cancel on the run.
	Cancel func(ctx context.Context) error
	// Answer lands the person's answer to question q on the run, and is
	// the entry it recorded, which settles at once; nil where it recorded
	// none, as where another answer won, whose own event settles it. It's
	// a *HeldError where another run holds the units an offer would apply.
	Answer func(ctx context.Context, q seam.Question, a Answer) (*seam.Entry, error)
	// SignIn does the delete sign-in to profile for the run, as each view
	// in the person's terminal does once the run waits for it (5.5.5): it
	// calls shown with the link and code once the cloud has given them, and
	// returns once the sign-in is done and its keys handed to the run, nil
	// then; a *SignInError where it came to nothing; or ctx's error, which
	// ends as the view stops wanting it, the sign-in landed elsewhere, the
	// run ended or the view did. nil starts none.
	SignIn func(ctx context.Context, profile config.ProfileName, shown func(DeviceSignIn)) error

	// signing is the sign-in the view has under way, nil where it has
	// none, and news what it says as it goes.
	signing *signing
	news    chan signInNews
	// caughtUp is whether the view has replayed every entry the record
	// held when it began: until then rows settle with no block between.
	caughtUp bool
	// asked is the question last drawn from nothing, by how many the run
	// had put, and askedAt when: a key read before then answers nothing.
	// answered is the question last answered here, which takes no more.
	asked, answered int
	askedAt         time.Time
	// signInAsked is the question whose sign-in was last drawn, and
	// signInAskedAt when: a key read before then rejects nothing.
	signInAsked   int
	signInAskedAt time.Time
}

// Run follows events until the view ends, and is how it ended. A hangup, a
// terminate signal or an interrupt the terminal didn't give as a key ends
// ctx, which detaches, never cancels, and exits cleanly whether or not the
// terminal is still there to say so. The terminal is left as it was
// however it ends.
func (f *Follower) Run(ctx context.Context, events <-chan Event) (end Ending, err error) {
	defer func() {
		if cerr := f.Out.Close(); err == nil && end != EndDetached {
			err = cerr
		}
	}()
	f.news = make(chan signInNews)
	defer f.stopSigningIn()
	tick := time.NewTicker(SpinnerFrame)
	defer tick.Stop()
	for {
		f.keepSigningIn(ctx)
		select {
		case n := <-f.news:
			if err := f.heard(n); err != nil {
				return EndGone, err
			}
		case <-ctx.Done():
			return f.hungUp()
		case ev, ok := <-events:
			if !ok && ctx.Err() != nil {
				return f.hungUp()
			}
			if !ok {
				return EndGone, nil
			}
			if ev.Err != nil {
				return EndGone, ev.Err
			}
			if done, end, err := f.take(ev); done {
				return end, err
			}
		case <-tick.C:
			back, err := f.Keyboard.back()
			if err != nil {
				return EndGone, err
			}
			if back {
				// As after a Ctrl-Z: what's asked is drawn from nothing.
				f.asked, f.signInAsked = 0, 0
			}
			if f.caughtUp && f.View.Live() {
				if err := f.draw(nil); err != nil {
					return EndGone, err
				}
			}
		case k := <-f.Keyboard.Keys:
			if done, end, err := f.key(ctx, k); done {
				return end, err
			}
		case <-f.Keyboard.Stops:
			err := suspend(f.Out, f.Keyboard)
			switch {
			case errors.Is(err, terminal.ErrHungUp) || ctx.Err() != nil:
				return f.hungUp()
			case err != nil:
				return EndGone, err
			}
			// A window closed while the process was stopped can still read
			// as a terminal, and fail the write instead: a hangup too. The
			// question, or the sign-in, is drawn from nothing, as if first.
			f.asked, f.signInAsked = 0, 0
			if err := f.draw(nil); err != nil {
				return f.hungUp()
			}
		}
	}
}

// suspend answers a Ctrl-Z: the block erased and the cursor shown, the
// process stopped with the terminal as it was, and once continued, the
// terminal set again; the view then draws its block from nothing.
func suspend(out Output, kb Keyboard) error {
	if err := out.Close(); err != nil {
		return err
	}
	return kb.Suspend()
}

// take settles ev, draws, and reports whether the view has ended, and how.
func (f *Follower) take(ev Event) (bool, Ending, error) {
	var rows []ink.Row
	if ev.CaughtUp {
		f.caughtUp = true
	} else {
		rows = f.View.Settle(ev.Entry, f.Screen().Width)
	}
	if err := f.draw(rows); err != nil {
		return true, EndGone, err
	}
	switch {
	case f.View.Approved():
		return true, EndApproved, nil
	case f.View.Finished():
		return true, EndClosed, nil
	case f.caughtUp && f.View.Waiting():
		return true, EndWaits, f.Out.Draw(f.View.Waits(f.Screen().Width), nil)
	}
	return false, 0, nil
}

// key takes a key: Ctrl-C asks whether to detach or cancel, and at that
// question d detaches, c cancels and Esc goes back. Enter answers nothing,
// nor does a key read in one burst with others, as a paste's are (decision
// 38). With no live block, Ctrl-C detaches at once.
func (f *Follower) key(ctx context.Context, k terminal.Key) (bool, Ending, error) {
	v := f.View
	switch {
	case k.Burst && k.Kind != terminal.KeyCtrlC:
		return false, 0, nil
	case k.Kind == terminal.KeyCtrlC && !v.Live():
		end, err := f.detach()
		return true, end, err
	case k.Kind == terminal.KeyCtrlC && v.Detaching():
		return false, 0, nil
	case k.Kind == terminal.KeyCtrlC:
		v.PutQuestion()
	case !v.Detaching() && v.Asking():
		return f.answer(ctx, k)
	case !v.Detaching() && v.SigningIn():
		return f.signInKey(ctx, k)
	case !v.Detaching():
		return false, 0, nil
	case k.Kind == terminal.KeyEsc:
		v.TakeQuestionDown()
	case k.Kind == terminal.KeyRune && k.Rune == 'd':
		end, err := f.detach()
		return true, end, err
	case k.Kind == terminal.KeyRune && k.Rune == 'c':
		v.CancelAsked()
		if err := f.Cancel(ctx); err != nil {
			return true, EndGone, err
		}
	default:
		return false, 0, nil
	}
	return false, 0, f.draw(nil)
}

// answer takes a key at the run's question: one keypress answers, a key
// read before the question was drawn is thrown away, and a key that
// answers nothing, Enter among them, does nothing (decision 38). Once an
// answer lands here, the question takes no other: the answer it recorded
// settles at once. q leaves a plan's offer standing as the command ends.
func (f *Follower) answer(ctx context.Context, k terminal.Key) (bool, Ending, error) {
	v := f.View
	if k.Kind != terminal.KeyRune || f.asked != v.Asks() || k.At.Before(f.askedAt) || f.answered == v.Asks() {
		return false, 0, nil
	}
	switch a := v.AnswerOf(k.Rune); a {
	case AnswerNone:
	case AnswerLeave:
		return true, EndLeft, f.Out.Draw(v.Leave(f.Screen().Width), nil)
	case AnswerApprove, AnswerReject:
		q, _ := v.Question()
		return f.land(ctx, q, a)
	}
	return false, 0, nil
}

// land lands a, the person's answer to q, and settles the entry it landed
// as: this answer, or another that won.
func (f *Follower) land(ctx context.Context, q seam.Question, a Answer) (bool, Ending, error) {
	v := f.View
	landed, err := f.Answer(ctx, q, a)
	if held, ok := errors.AsType[*HeldError](err); ok {
		v.HeldBy(held.By)
		return false, 0, f.draw(nil)
	}
	if err != nil {
		return true, EndGone, err
	}
	f.answered = v.Asks()
	if landed != nil {
		return f.take(Event{Entry: *landed})
	}
	return false, 0, nil
}

// detach clears the block to a line saying the run goes on, then where to
// follow it.
func (f *Follower) detach() (Ending, error) {
	return EndDetached, f.Out.Draw(f.View.Detach(f.Now(), f.Screen().Width), nil)
}

// hungUp detaches as a signal asks: the terminal may be gone, so what it
// can't be told doesn't fail the command.
func (f *Follower) hungUp() (Ending, error) {
	_, _ = f.detach() // a terminal that's hung up takes no more
	return EndDetached, nil
}

// draw writes rows that settle, and the block as it stands where the view
// has caught up and the terminal has room for it: replaying a run, rows
// settle with no block between them, and a terminal narrowed or shortened
// past the room, or left for its background, has its block erased until
// there's room again. Where no block shows the run's title, it settles
// once. Ctrl-C's question, up where no block can hold it, settles once as
// rows, to be answered below them.
func (f *Follower) draw(rows []ink.Row) error {
	screen := f.Screen()
	blocks := f.Out.Live() && screen.Roomy()
	v := f.View
	if !blocks {
		rows = append(rows, v.SettleTitle(screen.Width)...)
	}
	if f.caughtUp && v.Asking() && !v.QuestionAsked() && !blocks {
		rows = append(rows, v.AskQuestion(screen.Width)...)
	}
	if f.caughtUp && v.SignInToSettle() && !blocks {
		rows = append(rows, v.SettleSignIn(screen.Width, f.Now())...)
	}
	if v.Detaching() && !v.Asked() && !blocks {
		rows = append(rows, v.Ask(screen.Width)...)
	}
	var block []ink.Row
	if f.caughtUp && blocks {
		now := f.Now()
		block = v.Block(screen, Tick{Now: now, Frame: FrameAt(now)})
	}
	if err := f.Out.Draw(rows, block); err != nil {
		return err
	}
	if f.caughtUp && v.Asking() && f.asked != v.Asks() {
		return f.asking()
	}
	if f.caughtUp && v.SigningIn() && f.signInAsked != v.Asks() {
		return f.signingIn()
	}
	return nil
}

// asking marks the question up drawn from nothing, its keys fenced: every
// key read once the fence is up was typed once the question could be
// seen, so the question is asked as the fence goes up, and any key read
// before then is thrown away.
func (f *Follower) asking() error {
	if f.Keyboard.Fence != nil {
		if err := f.Keyboard.Fence(); err != nil {
			return err
		}
	}
	f.asked, f.askedAt = f.View.Asks(), f.Now()
	return nil
}

// signingIn marks the sign-in up drawn, its keys fenced as a question's
// are: a reject typed before it could be seen rejects nothing.
func (f *Follower) signingIn() error {
	if f.Keyboard.Fence != nil {
		if err := f.Keyboard.Fence(); err != nil {
			return err
		}
	}
	f.signInAsked, f.signInAskedAt = f.View.Asks(), f.Now()
	return nil
}
