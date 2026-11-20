package cli

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// Screen is the terminal a run's view draws on, as terminal.Screen gives
// it: its size, its background, and the keys typed at it.
type Screen interface {
	Size() (cols, rows int)
	Background() (ink.RGB, bool)
	OpenKeys() (terminal.KeySource, error)
}

// leastBlockRows is the least height a terminal draws a live block at;
// below it, or below the flow's least width, or where TERM is dumb, the
// rows settle with no block (design/terminal-ui.md, "The live region").
const leastBlockRows = 10

// display is where a command's views of runs draw: a terminal with the
// live block, a terminal without one, or plain text. It's chosen once a
// command, and every view the command draws shares it.
type display struct {
	out    flow.Output
	screen func() flow.Screen
	// keys are the keys typed at the terminal, nil where they aren't read:
	// where there's no live block, Ctrl-C stays an interrupt.
	keys terminal.KeySource
}

// display is the display a view draws on to w: the live region where
// stdout is a terminal that has room for it, the rows alone in colour where
// it's one that hasn't, and plain text at the flow's widest where it's
// none.
func (c commands) display(w io.Writer) (display, error) {
	getenv := c.getenv()
	screen := c.deps.Screen
	tty := c.deps.Terminals.Stdout && screen != nil
	pal := ink.Palette{Depth: ink.DepthOf(getenv, tty)}
	if !tty {
		return display{out: flow.NewLines(w, pal), screen: func() flow.Screen { return flow.Screen{Width: flow.MostWidth} }}, nil
	}
	if pal.Depth != ink.DepthNone {
		pal.Shade = shade(getenv, screen)
	}
	size := func() flow.Screen {
		cols, rows := screen.Size()
		return flow.Screen{Width: cols, Height: rows}
	}
	if !roomForBlock(getenv, size()) {
		return display{out: flow.NewLines(w, pal), screen: size}, nil
	}
	d := display{out: flow.NewRegion(w, pal, func() int { return size().Width }), screen: size}
	if !c.deps.Terminals.Stdin {
		return d, nil
	}
	keys, err := screen.OpenKeys()
	if err != nil {
		return display{}, err
	}
	d.keys = keys
	return d, nil
}

// roomForBlock reports whether a terminal of s has room for a live block:
// a size of zero is one the terminal didn't give.
func roomForBlock(getenv func(string) string, s flow.Screen) bool {
	if getenv("TERM") == "dumb" {
		return false
	}
	return (s.Width == 0 || s.Width >= flow.LeastWidth) && (s.Height == 0 || s.Height >= leastBlockRows)
}

// shade is the terminal's shade: as its background answers, else as
// COLORFGBG says, else dark.
func shade(getenv func(string) string, screen Screen) ink.Shade {
	if bg, ok := screen.Background(); ok {
		return ink.ShadeOf(bg)
	}
	if s, ok := ink.ShadeOfColorFGBG(getenv("COLORFGBG")); ok {
		return s
	}
	return ink.ShadeDark
}

func (c commands) getenv() func(string) string {
	if c.deps.Getenv == nil {
		return func(string) string { return "" }
	}
	return c.deps.Getenv
}

// keyC is the keys' channel, nil where none are read: a nil channel never
// gives one.
func (d display) keyC() <-chan terminal.Key {
	if d.keys == nil {
		return nil
	}
	return d.keys.C()
}

// close puts the terminal back as the display found it.
func (d display) close() error {
	if d.keys == nil {
		return nil
	}
	return d.keys.Close()
}

// view draws run in a display of its own, as the command that started it
// or watch with its code does, and is the command's exit.
func (c commands) view(cmd *cobra.Command, r runs.Repo, run *record.Run) (err error) {
	d, err := c.display(cmd.OutOrStdout())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := d.close(); err == nil {
			err = cerr
		}
	}()
	end, err := c.follow(cmd.Context(), r, run, d)
	if err != nil {
		return err
	}
	return c.ended(cmd.Context(), r, run, end)
}

// follow draws run on d from its first event until its view ends: a
// hangup, a terminate signal, or an interrupt that isn't a key typed at
// the view detaches it (4.8.7).
func (c commands) follow(ctx context.Context, r runs.Repo, run *record.Run, d display) (flow.Ending, error) {
	st, err := runs.State(ctx, run)
	if err != nil {
		return flow.EndGone, within(r, err)
	}
	ctx, stop := c.terminable(ctx)
	defer stop()
	events, done := followed(ctx, run)
	f := flow.Follower{
		View:   flow.NewView(flow.Options{Zone: c.deps.Now().Location(), Target: r.Target, Run: st.RunStarted}),
		Out:    d.out,
		Screen: d.screen,
		Now:    c.deps.Now,
		Keys:   d.keyC(),
		Cancel: c.cancelling(run),
	}
	end, err := f.Run(ctx, events)
	stop()
	done()
	if err != nil {
		return end, within(r, err)
	}
	return end, nil
}

// ended is the command's exit once its view of run ends as end: as the
// run's state says where it closed, 4 where it waits on a person the view
// can't ask, and 0 where the person detached (3.5).
func (c commands) ended(ctx context.Context, r runs.Repo, run *record.Run, end flow.Ending) error {
	switch end {
	case flow.EndWaits:
		return exit(statusWaiting)
	case flow.EndClosed:
		st, err := runs.State(ctx, run)
		if err != nil {
			return within(r, err)
		}
		return exit(endStatus(st))
	case flow.EndDetached, flow.EndGone:
	}
	return nil
}

// cancelling is how a view cancels run: as whoever runs the command, from
// the terminal. A run that has ended or is cancelling already takes no
// cancel, and its own events say so.
func (c commands) cancelling(run *record.Run) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := run.Cancel(ctx, c.deps.Terminals.by(), seam.ViaTerminal)
		if _, notWaiting := errors.AsType[*record.NotWaitingError](err); notWaiting {
			return nil
		}
		return err
	}
}

// followed gives run's events on a channel until ctx ends, and done waits
// for the goroutine reading them once ctx has.
func followed(ctx context.Context, run *record.Run) (<-chan flow.Event, func()) {
	c := make(chan flow.Event)
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(c)
		for f, err := range run.Follow(ctx) {
			select {
			case c <- flow.Event{Entry: f.Entry, CaughtUp: f.CaughtUp, Err: err}:
			case <-ctx.Done():
				return
			}
		}
	})
	return c, wg.Wait
}

// watchCommand follows a run as its starter's terminal draws it (3.1.8):
// the one code names, to its end; or, with none, the run waiting for
// approval whose plan expires first, else the newest running, and when
// that ends, or none is going, it waits for the next run until Ctrl-C.
func (c commands) watchCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "watch [code]",
		Short: "Follow a run as it happens, or wait for the next one",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				r, run, err := c.run(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return c.view(cmd, r, run)
			}
			r, err := c.open(cmd.Context())
			if err != nil {
				return err
			}
			return c.watchRepo(cmd, r)
		},
	}
}

// watchRepo follows the repo's runs one after another, waiting between
// them, until Ctrl-C, a detach, or a run that waits on a person.
func (c commands) watchRepo(cmd *cobra.Command, r runs.Repo) (err error) {
	ctx := cmd.Context()
	d, err := c.display(cmd.OutOrStdout())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := d.close(); err == nil {
			err = cerr
		}
	}()
	for followed := false; ctx.Err() == nil; followed = true {
		code, found, err := watched(ctx, r.Store)
		if err != nil {
			return within(r, err)
		}
		if !found {
			if code, found, err = c.idle(ctx, r, d, followed); err != nil || !found {
				return err
			}
		}
		run, err := r.Store.Run(code)
		if err != nil {
			return within(r, err)
		}
		end, err := c.follow(ctx, r, run, d)
		if err != nil {
			return err
		}
		if end != flow.EndClosed {
			return c.ended(ctx, r, run, end)
		}
	}
	return nil
}

// idle waits for the repo's next run, below the view of the one it
// followed where it did, and is it, false where the person stopped the
// wait.
func (c commands) idle(ctx context.Context, r runs.Repo, d display, below bool) (seam.Code, bool, error) {
	all, err := r.Store.List(ctx)
	if err != nil {
		return "", false, within(r, err)
	}
	ctx, stop := c.terminable(ctx)
	defer stop()
	w := flow.Waiter{
		Idle:   flow.Idle{Repo: c.homed(r.Root), Since: c.deps.Now(), Last: lastRun(all, r), Zone: c.deps.Now().Location(), Below: below},
		Out:    d.out,
		Screen: d.screen,
		Now:    c.deps.Now,
		Keys:   d.keyC(),
		Next:   func(ctx context.Context) (seam.Code, bool, error) { return watched(ctx, r.Store) },
	}
	code, found, err := w.Run(ctx)
	if err != nil {
		return "", false, within(r, err)
	}
	return code, found, nil
}

// homed is folder as people read it: under the home folder, from ~.
func (c commands) homed(folder string) string {
	home := c.getenv()("HOME")
	if home == "" {
		return folder
	}
	if rest, ok := strings.CutPrefix(folder, strings.TrimSuffix(home, "/")+"/"); ok {
		return "~/" + rest
	}
	return folder
}

// watched is the run watch with no code follows: the one waiting on a
// person whose plan expires first, else the newest running. A plan's open
// offer isn't followed (4.7.10).
func watched(ctx context.Context, s *record.Store) (seam.Code, bool, error) {
	all, err := s.List(ctx)
	if err != nil {
		return "", false, err
	}
	var waiting, going []record.RunState
	for _, st := range all {
		switch {
		case st.Unreadable != nil:
		case st.State == seam.StateWaiting || st.State == seam.StateSigningIn:
			waiting = append(waiting, st)
		case !st.State.Ended() && st.State != seam.StatePlanned:
			going = append(going, st)
		}
	}
	if len(waiting) > 0 {
		return slices.MinFunc(waiting, func(a, b record.RunState) int { return a.ExpiresAt.Compare(b.ExpiresAt) }).Code, true, nil
	}
	if len(going) > 0 {
		return slices.MaxFunc(going, func(a, b record.RunState) int { return a.StartedAt.Compare(b.StartedAt) }).Code, true, nil
	}
	return "", false, nil
}

// lastRun is the repo's newest readable run as idle names it, nil where
// it has none.
func lastRun(all []record.RunState, r runs.Repo) *flow.LastRun {
	var last *record.RunState
	for i, st := range all {
		if st.Unreadable == nil && (last == nil || st.StartedAt.After(last.StartedAt)) {
			last = &all[i]
		}
	}
	if last == nil {
		return nil
	}
	at := last.EndedAt
	if at.IsZero() {
		at = last.StartedAt
	}
	return &flow.LastRun{Code: last.Code, Verb: last.Verb, Target: r.Target(last.Target), State: last.State, At: at}
}
