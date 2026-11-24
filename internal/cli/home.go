package cli

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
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
// and stdout are a terminal that isn't dumb, its keys read; and else the
// runs going or waiting and the accounts' logins, printed. A key that
// leaves home for a run hands over to show, watch, plan or apply, as
// though that command were typed, once the terminal is put back.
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
	if !c.deps.Terminals.asks() || c.deps.Screen == nil || c.getenv()("TERM") == "dumb" {
		return c.homePlain(cmd, src)
	}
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
	if w.Logins, err = src.logins(ctx); err != nil {
		return within(src.r, err)
	}
	now := c.deps.Now()
	return c.printed(cmd, func(width int) []ink.Row { return home.Plain(w, width, now) })
}

// homeScreen draws home full screen until it's left, and is how.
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
// each tick; its units, as Terragrunt's discovery finds them once, their
// histories read again as the runs change; and the accounts' logins, read
// again every LoginsEvery. What's gathered behind home is gathered once
// start is called.
type homeSource struct {
	c   commands
	r   runs.Repo
	cwd string

	mu     sync.Mutex
	found  *lists.Listing[lists.Unit]
	failed error
	signed []home.Login
	// seen are the runs as the units' histories were last read for them.
	seen string
}

// start discovers the repo's units, and reads the accounts' logins, now
// and every LoginsEvery after, until ctx ends or stop is called; stop
// returns once they've stopped.
func (s *homeSource) start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		found, err := s.c.deps.Lists.Units(ctx, start.SurveyInput{Cwd: s.cwd, Whole: true})
		if _, none := errors.AsType[*terragrunt.NoUnitsError](err); none {
			found, err = lists.Listing[lists.Unit]{}, nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.found, s.failed = &found, err
	})
	wg.Go(func() {
		tick := time.NewTicker(LoginsEvery)
		defer tick.Stop()
		for {
			// A login that can't be read leaves the logins as they were:
			// accounts says why.
			if l, err := s.logins(ctx); err == nil {
				s.mu.Lock()
				s.signed = l
				s.mu.Unlock()
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
	return func() {
		cancel()
		wg.Wait()
	}
}

// World is home's world now: its units still being found until discovery
// ends; a discovery that failed is the error.
func (s *homeSource) World(ctx context.Context) (home.World, error) {
	w, err := s.runs(ctx)
	if err != nil {
		return home.World{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Logins = s.signed
	switch {
	case s.found == nil:
		w.Finding = true
		return w, nil
	case s.failed != nil:
		return home.World{}, within(s.r, s.failed)
	}
	if seen := fingerprint(w); seen != s.seen {
		if err := s.histories(ctx); err != nil {
			return home.World{}, within(s.r, err)
		}
		s.seen = seen
	}
	w.RootName, w.Units, w.Accounts = s.found.RootName, slices.Clone(s.found.Units), accountsOf(s.found.Units)
	return w, nil
}

// histories reads the found units' histories again.
func (s *homeSource) histories(ctx context.Context) error {
	paths := make([]unit.Path, len(s.found.Units))
	for i, u := range s.found.Units {
		paths[i] = u.Path
	}
	h, err := runs.Histories(ctx, s.r.Store, paths)
	if err != nil {
		return err
	}
	for i := range s.found.Units {
		s.found.Units[i].History = h[paths[i]]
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

// logins are the accounts' logins, as accounts reads them.
func (s *homeSource) logins(ctx context.Context) ([]home.Login, error) {
	accounts, err := s.c.deps.Lists.Accounts(ctx, s.cwd)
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
