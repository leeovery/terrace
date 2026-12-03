package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/fanout"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/unit"
)

// LoginsEvery is how often home reads the accounts' logins again, so one
// signed in elsewhere shows as it is.
const LoginsEvery = time.Minute

// resizer is a Screen that tells of each change to its size, as
// terminal.Screen does, until stopped.
type resizer interface {
	Resizes() (<-chan os.Signal, func())
}

// errNoKeys is why home prints its plain output in a terminal: its keys
// can't be read, as in a background job.
var errNoKeys = errors.New("the terminal's keys can't be read")

// home is terrace with no command (3.1.3): home full screen where stdin
// and stdout are a terminal that isn't dumb, its keys read, the
// environment's credentials asked for first where they may ask the person
// something (askPromptingFirst); and else the runs going or waiting and
// the accounts' logins, printed. A key that
// leaves home for a run hands over to show, watch, plan or apply, as
// though that command were typed, once the terminal is put back; what home
// gathered behind it, stopped as it ended, is waited for after.
func (c commands) home(cmd *cobra.Command) error {
	r, err := c.open(cmd.Context())
	if err != nil {
		return err
	}
	cwd, err := c.deps.Getwd()
	if err != nil {
		return err
	}
	src := &homeSource{c: c, r: r, cwd: cwd}
	defer src.wait()
	if !c.deps.Terminals.asks() || c.deps.Screen == nil || c.getenv()("TERM") == "dumb" {
		return c.homePlain(cmd, src)
	}
	c.askPromptingFirst(cmd.Context(), everyday...)
	left, err := c.homeScreen(cmd, src)
	if errors.Is(err, errNoKeys) {
		return c.homePlain(cmd, src)
	}
	if err != nil {
		return err
	}
	return c.leave(cmd, r, left)
}

// homePlain prints home's plain output: the runs going or waiting, and the
// accounts' logins.
func (c commands) homePlain(cmd *cobra.Command, src *homeSource) error {
	ctx, stop := c.terminable(cmd.Context())
	defer stop()
	w, err := src.runs(ctx)
	if err != nil {
		return err
	}
	e, err := c.deps.Lists.Estate(ctx, src.cwd)
	if err != nil {
		return within(src.r, err)
	}
	if w.Logins, err = src.logins(ctx, e); err != nil {
		return within(src.r, err)
	}
	now := c.deps.Now()
	return c.printed(cmd, func(width int) []ink.Row { return home.Plain(w, width, now) })
}

// homeScreen draws home full screen until it's left, and is how. What it
// gathers behind home is stopped as home ends, never waited for here, so
// the terminal's keys are given back at once.
func (c commands) homeScreen(cmd *cobra.Command, src *homeSource) (home.Leave, error) {
	var left home.Leave
	err := c.onDisplay(cmd.Context(), cmd.OutOrStdout(), func(ctx context.Context, d display) error {
		if d.w == nil || d.keys == nil {
			return errNoKeys
		}
		defer src.start(ctx)()
		w, err := src.World(ctx)
		if err != nil {
			return err
		}
		h := home.New(src, w)
		s := &screen.Surface{
			Out: d.w, Pal: d.pal, Now: c.deps.Now, Keyboard: d.keyboard(), Foreground: c.deps.Screen.Foreground, Resume: d.keys.Resume,
			Size: func() screen.Size {
				sc := d.screen()
				return screen.Size{Cols: sc.Width, Rows: sc.Height}
			},
		}
		if rs, ok := c.deps.Screen.(resizer); ok {
			resizes, stop := rs.Resizes()
			defer stop()
			s.Resizes = resizes
		}
		if err := s.Run(ctx, h); err != nil {
			return err
		}
		left = h.Left()
		return nil
	})
	return left, err
}

// leave runs what a key that left home asked for, as the command it names
// would: show or watch a run by its code, plan or apply a folder, written
// from the folder terrace runs in.
func (c commands) leave(cmd *cobra.Command, r runs.Repo, l home.Leave) error {
	var args []string
	switch l.Action {
	case home.ActionShow:
		args = []string{"show", string(l.Code)}
	case home.ActionWatch:
		args = []string{"watch", string(l.Code)}
	case home.ActionPlan:
		args = []string{"plan", r.Target(l.Target)}
	case home.ActionApply:
		args = []string{"apply", r.Target(l.Target)}
	case home.ActionNone:
		return nil
	}
	sub, rest, err := cmd.Root().Find(args)
	if err != nil {
		return err
	}
	sub.SetContext(cmd.Context())
	return sub.RunE(sub, rest)
}

// homeSource is home's world as the repo has it: its runs, read again at
// each tick; its units, as one discovery of the whole repo finds them,
// those the last one kept shown until it has (decision 76), their
// histories read again as the runs change; and the accounts' logins, asked
// of the cloud again every LoginsEvery. What's gathered behind home is
// gathered once start is called.
type homeSource struct {
	c   commands
	r   runs.Repo
	cwd string
	wg  sync.WaitGroup

	mu       sync.Mutex
	rootName string
	units    []lists.Unit
	// found is whether this discovery has found the units, and generation
	// counts the times the units were replaced, so histories read for
	// those replaced aren't kept.
	found      bool
	generation int
	failed     error
	// signed are the logins as last asked, and checked whether they've
	// been asked once yet.
	signed  []home.Login
	checked bool
	// seen are the runs as the units' histories were last read for them.
	seen string
}

// start shows the units the last discovery kept, then discovers the
// repo's units and, once found, keeps them and asks the cloud of the
// accounts' logins, now and every LoginsEvery after, until ctx ends or
// stop is called. A panic behind home is home's error, so the terminal is
// still put back.
func (s *homeSource) start(ctx context.Context) (stop func()) {
	if b, err := s.r.Store.Found(s.r.Root); err == nil {
		if e, ok := estateKept(b); ok {
			s.rootName, s.units = e.RootName, e.Units
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	s.wg.Go(func() {
		defer func() {
			if p := recover(); p != nil {
				s.fail(panicError{value: p})
			}
		}()
		e, err := s.c.deps.Lists.Estate(ctx, s.cwd)
		if err != nil {
			s.fail(err)
			return
		}
		s.keep(e)
		s.watchLogins(ctx, e)
	})
	return cancel
}

// panicError is a panic behind home, as home's error: of the state kind,
// as a panic reading a run's record is. It reads on one line, as the value
// panicked with, without the stack it was carried with.
type panicError struct{ value any }

func (e panicError) Error() string {
	return fmt.Sprintf("home's discovery or logins panicked: %v", fanout.ValueOf(e.value))
}

func (panicError) Kind() errkind.Kind { return errkind.KindState }

// wait returns once what start began has stopped.
func (s *homeSource) wait() { s.wg.Wait() }

// fail makes err home's.
func (s *homeSource) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failed = err
}

// keep makes e's units home's, and keeps them for the next home to open
// on. A discovery that can't be kept is home's still: the next opens on
// what was kept before.
func (s *homeSource) keep(e lists.Estate) {
	if b, err := keptOf(e); err == nil {
		_ = s.r.Store.KeepFound(s.r.Root, b)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rootName, s.units, s.found, s.seen = e.RootName, e.Units, true, ""
	s.generation++
}

// watchLogins asks the cloud of e's logins now and every LoginsEvery after,
// until ctx ends. A login that can't be asked leaves the logins as they
// were: accounts says why.
func (s *homeSource) watchLogins(ctx context.Context, e lists.Estate) {
	tick := time.NewTicker(LoginsEvery)
	defer tick.Stop()
	for {
		l, err := s.logins(ctx, e)
		s.mu.Lock()
		if err == nil {
			s.signed = l
		}
		s.checked = true
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// World is home's world now: its units still being found until discovery
// ends, those it last kept meanwhile; a discovery that failed is the
// error. The units' histories are read again, out of the lock, once the
// runs have changed.
func (s *homeSource) World(ctx context.Context) (home.World, error) {
	w, err := s.runs(ctx)
	if err != nil {
		return home.World{}, err
	}
	s.mu.Lock()
	units, generation, seen := slices.Clone(s.units), s.generation, s.seen
	w.RootName, w.Logins, w.CheckingLogins, w.Finding = s.rootName, s.signed, !s.checked, !s.found
	failed := s.failed
	s.mu.Unlock()
	if failed != nil {
		return home.World{}, within(s.r, failed)
	}
	if now := fingerprint(w); now != seen {
		if err := s.histories(ctx, units); err != nil {
			return home.World{}, within(s.r, err)
		}
		s.mu.Lock()
		if s.generation == generation {
			s.units, s.seen = slices.Clone(units), now
		}
		s.mu.Unlock()
	}
	w.Units, w.Accounts = units, accountsOf(units)
	return w, nil
}

// histories reads units' histories again.
func (s *homeSource) histories(ctx context.Context, units []lists.Unit) error {
	paths := make([]unit.Path, len(units))
	for i, u := range units {
		paths[i] = u.Path
	}
	h, err := runs.Histories(ctx, s.r.Store, paths)
	if err != nil {
		return err
	}
	for i := range units {
		units[i].History = h[paths[i]]
	}
	return nil
}

// fingerprint is w's runs as their codes and states: the units' histories
// change only as it does.
func fingerprint(w home.World) string {
	var b strings.Builder
	for _, r := range slices.Concat(w.Going, w.Recent) {
		b.WriteString(string(r.Code) + " " + string(r.State) + "\n")
	}
	return b.String()
}

// accountsOf are the folders of units' accounts, in the order their units
// come; nil where none is in one.
func accountsOf(units []lists.Unit) []unit.Path {
	var out []unit.Path
	for _, u := range units {
		if !u.Account.IsZero() && !slices.Contains(out, u.Account) {
			out = append(out, u.Account)
		}
	}
	return out
}

// runs is home's world as the kept runs have it: those going or waiting,
// and the rest, each newest first.
func (s *homeSource) runs(ctx context.Context) (home.World, error) {
	all, err := s.r.Store.List(ctx)
	if err != nil {
		return home.World{}, within(s.r, err)
	}
	now := s.c.deps.Now()
	w := home.World{Repo: s.c.homed(s.r.Root), Zone: now.Location()}
	for _, st := range all {
		run := s.listed(st)
		if st.Unreadable == nil && !st.State.Ended() {
			w.Going = append(w.Going, run)
			continue
		}
		w.Recent = append(w.Recent, run)
	}
	return w, nil
}

// listed is st as the lists show it.
func (s *homeSource) listed(st record.RunState) listview.Run {
	run := listview.Run{RunState: st, Progress: progressOf(s.r.Store, st)}
	if !st.Target.IsZero() {
		run.Target = s.r.Target(st.Target)
	}
	return run
}

// logins are e's accounts' logins, asked of the cloud as accounts asks.
func (s *homeSource) logins(ctx context.Context, e lists.Estate) ([]home.Login, error) {
	accounts, err := s.c.deps.Lists.Logins(ctx, e, nil)
	if err != nil {
		return nil, err
	}
	when := s.c.when()
	out := make([]home.Login, len(accounts))
	for i, a := range accounts {
		out[i] = home.LoginOf(listview.Account{Account: a}, when)
	}
	return out, nil
}
