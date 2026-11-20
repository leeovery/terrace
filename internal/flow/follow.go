package flow

import (
	"context"
	"errors"
	"os"
	"time"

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

// The endings: the run's close settled; the run waits on a person this view
// can't ask; the person detached, or a hangup or terminate signal did; or
// the record's events stopped coming.
const (
	EndClosed Ending = iota
	EndWaits
	EndDetached
	EndGone
)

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

	// caughtUp is whether the view has replayed every entry the record
	// held when it began: until then rows settle with no block between.
	caughtUp bool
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
	tick := time.NewTicker(SpinnerFrame)
	defer tick.Stop()
	for {
		select {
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
			// as a terminal, and fail the write instead: a hangup too.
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
	case f.View.Finished():
		return true, EndClosed, nil
	case f.caughtUp && f.View.Waiting():
		return true, EndWaits, f.Out.Draw(f.View.Waits(f.Screen().Width), nil)
	}
	return false, 0, nil
}

// key takes a key: Ctrl-C asks whether to detach or cancel, and at that
// question d detaches, c cancels and Esc goes back. Enter answers nothing.
// With no live block, Ctrl-C detaches at once.
func (f *Follower) key(ctx context.Context, k terminal.Key) (bool, Ending, error) {
	v := f.View
	switch {
	case k.Kind == terminal.KeyCtrlC && !v.Live():
		end, err := f.detach()
		return true, end, err
	case k.Kind == terminal.KeyCtrlC && v.Detaching():
		return false, 0, nil
	case k.Kind == terminal.KeyCtrlC:
		v.PutQuestion()
	case !v.Detaching():
		return false, 0, nil
	case k.Kind == terminal.KeyEsc:
		v.TakeQuestionDown()
	case k.Kind == terminal.KeyRune && k.Rune == 'd':
		end, err := f.detach()
		return true, end, err
	case k.Kind == terminal.KeyRune && k.Rune == 'c':
		v.TakeQuestionDown()
		if err := f.Cancel(ctx); err != nil {
			return true, EndGone, err
		}
	default:
		return false, 0, nil
	}
	return false, 0, f.draw(nil)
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
// there's room again. Ctrl-C's question, up where no block can hold it,
// settles once as rows, to be answered below them.
func (f *Follower) draw(rows []ink.Row) error {
	screen := f.Screen()
	blocks := f.Out.Live() && screen.Roomy()
	v := f.View
	if v.Detaching() && !v.Asked() && !blocks {
		rows = append(rows, v.Ask(screen.Width)...)
	}
	var block []ink.Row
	if f.caughtUp && blocks {
		now := f.Now()
		block = v.Block(screen, Tick{Now: now, Frame: frameAt(now)})
	}
	return f.Out.Draw(rows, block)
}
