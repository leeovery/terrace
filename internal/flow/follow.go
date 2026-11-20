package flow

import (
	"context"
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

// Follower draws a run as it happens: every row settled so far, then, once
// caught up, the live block, redrawn on every event and every spinner
// frame, until the run closes, waits on a person, or the person detaches.
type Follower struct {
	View *View
	Out  Output
	// Screen is the terminal's size now, read again at every draw.
	Screen func() Screen
	Now    func() time.Time
	// Keys are the keys typed at the terminal, nil where stdin isn't one.
	Keys <-chan terminal.Key
	// Cancel lands a cancel on the run.
	Cancel func(ctx context.Context) error

	// caughtUp is whether the view has replayed every entry the record
	// held when it began: until then rows settle with no block between.
	caughtUp bool
}

// Run follows events until the view ends, and is how it ended. A hangup, a
// terminate signal or an interrupt the terminal didn't give as a key ends
// ctx, which detaches, never cancels. The terminal is left as it was
// however it ends.
func (f *Follower) Run(ctx context.Context, events <-chan Event) (end Ending, err error) {
	defer func() {
		if cerr := f.Out.Close(); err == nil {
			err = cerr
		}
	}()
	tick := time.NewTicker(SpinnerFrame)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return f.detach()
		case ev, ok := <-events:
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
		case k := <-f.Keys:
			if done, end, err := f.key(ctx, k); done {
				return end, err
			}
		}
	}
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
	case k.Kind == terminal.KeyCtrlC:
		v.SetDetaching(true)
	case !v.Detaching():
		return false, 0, nil
	case k.Kind == terminal.KeyEsc:
		v.SetDetaching(false)
	case k.Kind == terminal.KeyRune && k.Rune == 'd':
		end, err := f.detach()
		return true, end, err
	case k.Kind == terminal.KeyRune && k.Rune == 'c':
		v.SetDetaching(false)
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

// draw writes rows that settle, and the block as it stands where the view
// has caught up: replaying a run, rows settle with no block between them.
func (f *Follower) draw(rows []ink.Row) error {
	var block []ink.Row
	if f.caughtUp {
		now := f.Now()
		block = f.View.Block(f.Screen(), Tick{Now: now, Frame: frameAt(now)})
	}
	return f.Out.Draw(rows, block)
}
