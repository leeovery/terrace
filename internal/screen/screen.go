// Package screen is the full-screen surface home draws on
// (design/terminal-ui.md, "The full-screen views"): the terminal's
// alternate screen, entered and left so the terminal ends as it was, a
// view drawn whole into it and drawn again on every key, resize and
// second, and at every spinner frame while something it shows is under
// way, and the person's Ctrl-Z. It holds the key line too.
package screen

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/terminal"
)

// Size is a terminal's size, in columns and rows.
type Size struct {
	Cols, Rows int
}

// LeastCols is the fewest columns a full-screen view is laid out at: a
// narrower terminal is drawn as at these, and shows what fits. A view is
// laid out at the terminal's own height, however short.
const LeastCols = flow.LeastWidth

// Laid is the size a view is laid out at on a terminal of s.
func (s Size) Laid() Size {
	return Size{Cols: max(s.Cols, LeastCols), Rows: max(s.Rows, 1)}
}

// View is what the surface draws: laid out whole at a size, as it stands
// at a moment; taking the keys typed at it; and told of each second, to
// read again what it shows.
type View interface {
	Draw(size Size, now time.Time) []ink.Row
	// Key takes k, and reports whether the view is done.
	Key(ctx context.Context, k terminal.Key) (bool, error)
	Tick(ctx context.Context, now time.Time) error
}

// ShownView is a view told when the frame it last drew is on the screen:
// once the frame's write returns, or once it's found the same as the frame
// on the screen and written again not at all. A key read before then was
// typed at the frame before.
type ShownView interface {
	View
	Shown(at time.Time)
}

// BusyView is a view that shows something under way while Busy says so, a
// spinner turning: the surface draws it again at every spinner frame
// meanwhile, and otherwise only as it's told of the time (decision 85).
type BusyView interface {
	View
	Busy() bool
}

// The escapes the surface writes: the alternate screen entered and left,
// the cursor hidden and shown, the cursor home, the rest of a row erased,
// and a frame's writes held together, as terminals that know synchronized
// output draw them at once.
const (
	enterScreen = "\x1b[?1049h"
	leaveScreen = "\x1b[?1049l"
	hideCursor  = "\x1b[?25l"
	showCursor  = "\x1b[?25h"
	home        = "\x1b[H"
	eraseRest   = "\x1b[K"
	eraseBelow  = "\x1b[J"
	syncStart   = "\x1b[?2026h"
	syncEnd     = "\x1b[?2026l"
)

// Enter and Leave are what the surface writes as it takes the alternate
// screen, and as it gives it back with the cursor shown.
const (
	Enter = enterScreen + hideCursor
	Leave = leaveScreen + showCursor
)

// TickEvery is how often a view is told of the time.
const TickEvery = time.Second

// Surface draws a view on the terminal's alternate screen until the view
// is done, its context ends, or the terminal hangs up, and leaves the
// terminal as it was however it ends, a panic included.
type Surface struct {
	Out io.Writer
	Pal ink.Palette
	// Size is the terminal's size now, read again at every draw.
	Size func() Size
	Now  func() time.Time
	// Keyboard is the keys typed, and Ctrl-Z.
	Keyboard flow.Keyboard
	// Resizes tells of each change to the terminal's size; nil tells of
	// none, and the view is drawn at its new size at the next key or tick.
	Resizes <-chan os.Signal
	// Foreground reports whether the process is in the terminal's
	// foreground, and Resume sets the keys to be read again once it is: a
	// process continued in the background, as bg continues it, takes the
	// screen back only once it's brought to the foreground. nil Foreground,
	// it always is; nil Resume, the keys need nothing.
	Foreground func() bool
	Resume     func() error

	// away is whether the screen is the shell's: given back for Ctrl-Z, and
	// left to the shell where the process is continued in the background,
	// until it's brought back.
	away bool
	// written is the frame last written, so one the same isn't written
	// again; empty where the screen was taken afresh.
	written string
	// writtenAt is the terminal's size the frame on the screen was written
	// at.
	writtenAt Size
	// shownAt is when the frame first written since the screen was last
	// taken, or the terminal resized, was on it: a key read before then
	// was typed at what the person couldn't see, and is thrown away
	// (decision 38). retaken is whether that frame is still to be written.
	shownAt time.Time
	retaken bool
}

// Run draws v until it's done or ctx ends. Every key read before the
// frame that took the screen was on it, as Run starts, as the process is
// back in the foreground after Ctrl-Z, and as the terminal is resized, is
// thrown away, as a question's are (decision 38); so is one read while the
// screen is the shell's. A terminal that hung up, as a signal ending ctx says or as it did
// while the process was stopped, is no failure: it's left as it can be. A
// screen already given back to the shell isn't given back again.
func (s *Surface) Run(ctx context.Context, v View) (err error) {
	if _, err := io.WriteString(s.Out, Enter); err != nil {
		return err
	}
	defer func() {
		if s.away {
			return
		}
		_, lerr := io.WriteString(s.Out, Leave)
		switch {
		case ctx.Err() != nil:
			err = nil
		case err == nil:
			err = lerr
		}
	}()
	tick := time.NewTicker(TickEvery)
	defer tick.Stop()
	frame := time.NewTicker(flow.SpinnerFrame)
	defer frame.Stop()
	s.retake()
	if err := s.draw(v); err != nil {
		return err
	}
	for {
		done, err := s.next(ctx, v, tick.C, busy(v, frame.C))
		if done || err != nil || ctx.Err() != nil {
			return err
		}
		if err := s.draw(v); err != nil {
			return err
		}
	}
}

// busy is frame where v shows something under way, and else nil, which
// never comes.
func busy(v View, frame <-chan time.Time) <-chan time.Time {
	if b, ok := v.(BusyView); ok && b.Busy() {
		return frame
	}
	return nil
}

// next waits for what changes the view: a key, a resize, a second gone, a
// spinner frame where frame comes, or Ctrl-Z; and reports whether the view
// is done.
func (s *Surface) next(ctx context.Context, v View, tick, frame <-chan time.Time) (bool, error) {
	select {
	case <-ctx.Done():
		return true, nil
	case <-frame:
	case k := <-s.Keyboard.Keys:
		return s.key(ctx, v, k)
	case <-s.Resizes:
		s.retake()
	case <-tick:
		if s.away {
			return false, s.comeBack(ctx, v)
		}
		return false, v.Tick(ctx, s.Now())
	case <-s.Keyboard.Stops:
		err := s.suspend(ctx, v)
		if errors.Is(err, terminal.ErrHungUp) {
			return true, nil
		}
		return false, err
	}
	return false, nil
}

// key gives v k, where it was read once the frame that took the screen
// was on it. Where the terminal was resized and the frame at its new size
// isn't written yet, as a resize waiting as k comes says, or a size other
// than the frame's was written at, k was typed at what had moved: the
// frame is drawn, and k thrown away.
func (s *Surface) key(ctx context.Context, v View, k terminal.Key) (bool, error) {
	if s.resized() {
		s.retake()
		return false, s.draw(v)
	}
	if s.away || s.retaken || k.At.Before(s.shownAt) {
		return false, nil
	}
	return v.Key(ctx, k)
}

// resized reports whether the terminal was resized since the frame on the
// screen was written: a resize waiting, or its size now another.
func (s *Surface) resized() bool {
	select {
	case <-s.Resizes:
		return true
	default:
	}
	return !s.away && s.Size() != s.writtenAt
}

// retake has the next frame take the screen: written whole, and stamped as
// on it once written.
func (s *Surface) retake() { s.retaken, s.written = true, "" }

// suspend answers a Ctrl-Z: the alternate screen left and the cursor
// shown, the process stopped with the terminal as it was, and once
// continued in the foreground, the screen taken again and the view read
// afresh. Continued in the background, it leaves the screen to the shell
// until it's brought back. It's terminal.ErrHungUp where the terminal hung
// up meanwhile.
func (s *Surface) suspend(ctx context.Context, v View) error {
	if _, err := io.WriteString(s.Out, Leave); err != nil {
		return err
	}
	s.away, s.written = true, ""
	if err := s.Keyboard.Suspend(); err != nil {
		return err
	}
	if s.Foreground != nil && !s.Foreground() {
		return nil
	}
	s.away = false
	s.retake()
	if _, err := io.WriteString(s.Out, Enter); err != nil {
		return err
	}
	return v.Tick(ctx, s.Now())
}

// comeBack takes the screen again once the process is back in the
// foreground: its keys read again, and the view read afresh.
func (s *Surface) comeBack(ctx context.Context, v View) error {
	if !s.Foreground() {
		return nil
	}
	s.away = false
	s.retake()
	if s.Resume != nil {
		if err := s.Resume(); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(s.Out, Enter); err != nil {
		return err
	}
	return v.Tick(ctx, s.Now())
}

// draw writes v's frame at the terminal's size now, but where it's the
// frame last written, or the screen is the shell's; and tells v, where it
// asks, once the frame is on the screen. The first frame since the screen
// was taken is stamped as on it once its write returns, and the keys
// fenced, so every key typed before it could be seen is thrown away.
func (s *Surface) draw(v View) error {
	if s.away {
		return nil
	}
	size := s.Size()
	w := Write(v.Draw(size.Laid(), s.Now()), size, s.Pal)
	if w != s.written {
		if _, err := io.WriteString(s.Out, w); err != nil {
			return err
		}
		s.written, s.writtenAt = w, size
	}
	if sv, ok := v.(ShownView); ok {
		sv.Shown(s.Now())
	}
	if !s.retaken {
		return nil
	}
	s.retaken, s.shownAt = false, s.Now()
	if s.Keyboard.Fence != nil {
		return s.Keyboard.Fence()
	}
	return nil
}

// Write is rows as the surface writes them to a terminal of size, in one
// write: from its top left, each row drawn and the rest of it erased, cut
// to the terminal's width, as many as it has rows, and where they're fewer,
// the screen erased below them, from the row after. A row that fills its
// line has nothing after it to erase: a terminal waiting to wrap there
// would erase its last cell.
func Write(rows []ink.Row, size Size, pal ink.Palette) string {
	var b strings.Builder
	b.WriteString(syncStart + home)
	n := len(rows)
	if size.Rows > 0 {
		n = min(n, size.Rows)
	}
	for i := range n {
		if i > 0 {
			b.WriteString("\r\n")
		}
		row := rows[i]
		if size.Cols > 0 {
			row = row.Cut(size.Cols)
		}
		b.WriteString(row.Encode(pal))
		if size.Cols <= 0 || row.Width() < size.Cols {
			b.WriteString(eraseRest)
		}
	}
	switch {
	case n == 0:
		b.WriteString(eraseBelow)
	case size.Rows <= 0 || n < size.Rows:
		b.WriteString("\r\n" + eraseBelow)
	}
	b.WriteString(syncEnd)
	return b.String()
}
