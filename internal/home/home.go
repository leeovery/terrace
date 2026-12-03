package home

import (
	"context"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/unit"
)

// Source is where home reads its world from, again every second.
type Source interface {
	World(ctx context.Context) (World, error)
}

// Action is what a key that leaves home does next, in the flow (decision
// 75): nothing, where home is left with q, Esc or Ctrl-C; or show, watch,
// plan or apply.
type Action uint8

// The actions.
const (
	ActionNone Action = iota
	ActionShow
	ActionWatch
	ActionPlan
	ActionApply
)

// Leave is how home was left: what's done next, and with what, a run's
// code for show and watch, a folder for plan and apply.
type Leave struct {
	Action Action
	Code   seam.Code
	Target unit.Path
}

// Home is the view: the world as last read, laid out in columns, where the
// cursor is in each, and the search while one is open.
type Home struct {
	source Source
	world  World
	est    *estate
	// level is the column the cursor is in, and open what's open in each,
	// by its path: the cursor's row in its own column, and the row each
	// column to its left has open.
	level int
	open  [levels]unit.Path
	find  *search
	left  Leave
	// drawnAt is the moment home was last drawn at.
	drawnAt time.Time
	// sight is what s, w, p and a act on (decision 76): the cursor's row as
	// the frame on the screen drew it, zero where it drew none; and since
	// is, for each action key, the moment a frame on the screen first
	// showed what it would act on there. drawing is the cursor's row as the
	// frame last drawn draws it, in sight once that frame is on the screen.
	sight, drawing sighted
	since          map[Action]time.Time
}

var _ screen.ShownView = (*Home)(nil)

// sighted is the cursor's row as a frame drew it, and what each action key
// would act on there: its path, which p and a plan or apply, and the runs s
// would show and w would watch, empty where there's none.
type sighted struct {
	path        unit.Path
	show, watch seam.Code
}

// New is home over src, its world w as first read.
func New(src Source, w World) *Home {
	h := &Home{source: src, level: levelUnits, since: map[Action]time.Time{}}
	h.take(w)
	return h
}

// Left is how home was left.
func (h *Home) Left() Leave { return h.left }

// take makes w the world home shows, the cursor kept where it was where
// that's still there, else on the first row.
func (h *Home) take(w World) {
	h.world, h.est = w, estateOf(w)
	h.settle()
	if h.find != nil {
		h.find.take(h)
	}
}

// settle puts each column's cursor on a row of its list, as the columns
// to its left have open: where it was, where that's still there, else on
// the first.
func (h *Home) settle() {
	for l := range levels {
		list := h.est.list(l, h.open)
		if at(list, h.open[l]) < 0 && len(list) > 0 {
			h.open[l] = list[0].path
		}
		if len(list) == 0 {
			h.open[l] = unit.Path{}
		}
	}
}

// at is the place in list with path p, -1 where none has it.
func at(list []place, p unit.Path) int {
	for i, pl := range list {
		if pl.path == p {
			return i
		}
	}
	return -1
}

// Tick reads the world again.
func (h *Home) Tick(ctx context.Context, _ time.Time) error {
	if h.source == nil {
		return nil
	}
	w, err := h.source.World(ctx)
	if err != nil {
		return err
	}
	h.take(w)
	return nil
}

// Busy reports whether home shows something under way, its spinner
// turning: discovery finding units, or the logins being checked.
func (h *Home) Busy() bool { return h.world.Finding || h.world.CheckingLogins }

// Draw lays home out at size, at now: the columns, or the search. It
// keeps the row under the cursor and what it would act on, where it draws
// it, for Shown.
func (h *Home) Draw(size screen.Size, now time.Time) []ink.Row {
	h.drawnAt, h.drawing = now, sighted{}
	c := newCanvas(size)
	if h.find != nil {
		h.drawSearch(c, now)
	} else {
		h.drawColumns(c, now)
	}
	return c.rows
}

// Shown takes the frame last drawn as on the screen from at: what it drew
// under the cursor is what the action keys act on, each from at where what
// it would act on changed, and from when it was first shown where it
// didn't, however often the frame is drawn again.
func (h *Home) Shown(at time.Time) {
	d, was := h.drawing, h.sight
	moved := d.path != was.path
	changed := map[Action]bool{
		ActionPlan: moved, ActionApply: moved, ActionShow: moved || d.show != was.show, ActionWatch: moved || d.watch != was.watch,
	}
	for a, c := range changed {
		if c {
			h.since[a] = at
		}
	}
	h.sight = d
}

// Key takes k: q, Esc and Ctrl-C leave at once; s, w, p and a leave to show,
// watch, plan or apply what's under the cursor, where there's a run to show
// or watch, and it's in sight; / opens the search, which takes the keys
// while it's open; the rest move the cursor.
func (h *Home) Key(_ context.Context, k terminal.Key) (bool, error) {
	if h.find != nil {
		return h.find.key(h, k), nil
	}
	switch k.Kind {
	case terminal.KeyEsc, terminal.KeyCtrlC:
		return true, nil
	case terminal.KeyUp:
		h.move(-1)
	case terminal.KeyDown:
		h.move(1)
	case terminal.KeyLeft:
		h.level = max(h.level-1, levelAccounts)
	case terminal.KeyRight, terminal.KeyEnter:
		h.in()
	case terminal.KeyRune:
		return h.rune(k), nil
	case terminal.KeyBackspace:
	}
	return false, nil
}

// rune takes a character typed at the columns, and reports whether home
// is left.
func (h *Home) rune(k terminal.Key) bool {
	switch k.Rune {
	case 'q':
		return true
	case '/':
		h.find = &search{}
		h.find.take(h)
		return false
	}
	actions := map[rune]Action{'s': ActionShow, 'w': ActionWatch, 'p': ActionPlan, 'a': ActionApply}
	if a, ok := actions[k.Rune]; ok && h.seen(k, a) {
		return h.leave(a, h.sight)
	}
	return false
}

// seen reports whether k, a key that does a, acts on what the person can
// see (decision 76): the cursor's row on the screen where the cursor is
// now, k read once a frame on the screen showed what a would act on there,
// and typed alone, never in a burst.
func (h *Home) seen(k terminal.Key, a Action) bool {
	return !k.Burst && !h.sight.path.IsZero() && h.sight.path == h.cursor() && !k.At.Before(h.since[a])
}

// leave leaves home to do a with the row as the frame drew it, and reports
// whether it can: show needs the run the frame had it show, and watch the
// run it had it watch.
func (h *Home) leave(a Action, at sighted) bool {
	l := Leave{Action: a, Target: at.path}
	switch a {
	case ActionShow:
		l.Code = at.show
	case ActionWatch:
		l.Code = at.watch
	case ActionPlan, ActionApply, ActionNone:
	}
	if (a == ActionShow || a == ActionWatch) && l.Code == "" {
		return false
	}
	h.left = l
	return true
}

// cursor is the path of what's under the cursor, zero where nothing is.
func (h *Home) cursor() unit.Path { return h.open[h.level] }

// move moves the cursor by d rows in its column, as far as its ends.
func (h *Home) move(d int) {
	list := h.est.list(h.level, h.open)
	if len(list) == 0 {
		return
	}
	i := min(max(at(list, h.open[h.level])+d, 0), len(list)-1)
	h.open[h.level] = list[i].path
	h.settle()
}

// in moves the cursor into the column to the right, where there's one.
func (h *Home) in() {
	if h.level < levelUnits && len(h.est.list(h.level+1, h.open)) > 0 {
		h.level++
	}
}

// heldBy are the runs that hold any unit at or under p, as the kept runs
// say, in the order the units come.
func (h *Home) heldBy(p unit.Path) []seam.Code {
	var out []seam.Code
	for _, u := range h.world.Units {
		if !u.Path.Under(p) {
			continue
		}
		for _, hd := range u.Holding {
			if hd.Unreadable == nil && !slices.Contains(out, hd.Run) {
				out = append(out, hd.Run)
			}
		}
	}
	return out
}

// shown is the run s shows for p: the first that holds it, else, for a
// unit, the run that last applied it; empty where there's none.
func (h *Home) shown(p unit.Path) seam.Code {
	if held := h.heldBy(p); len(held) > 0 {
		return held[0]
	}
	for _, u := range h.world.Units {
		if u.Path == p && u.LastApply != nil {
			return u.LastApply.Run
		}
	}
	return ""
}

// watched is the run w follows for p: the first going or waiting that
// holds it; empty where there's none.
func (h *Home) watched(p unit.Path) seam.Code {
	for _, c := range h.heldBy(p) {
		if h.world.running(c) != nil {
			return c
		}
	}
	return ""
}
