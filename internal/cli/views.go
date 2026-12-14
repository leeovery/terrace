package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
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
// it: its size and whether the process is in its foreground, the keys
// typed at it, the terminal asked what ask says as they're opened, and the
// person's Ctrl-Z, nil where the process started with it ignored.
type Screen interface {
	Size() (cols, rows int)
	Foreground() bool
	OpenKeys(ask terminal.Ask) (terminal.KeySource, error)
	// Background is the terminal's background, asked alone, its keys read
	// only for the answer.
	Background(ctx context.Context) (ink.RGB, bool, error)
	TakeStops() terminal.StopSource
}

// display is where a command's views of runs draw: a terminal with the
// live block, a dumb terminal, which takes rows alone, or plain text. It's
// chosen once a command, and every view the command draws shares it.
type display struct {
	out    flow.Output
	screen func() flow.Screen
	// w is the terminal itself, and pal its colours, for the full-screen
	// view, which takes it whole; nil w where it's no terminal, or a dumb
	// one.
	w   io.Writer
	pal ink.Palette
	// keys are the keys typed at the terminal, nil where they aren't read:
	// where stdin is no terminal in the foreground, Ctrl-C stays an
	// interrupt.
	keys terminal.KeySource
	// stops are the person's Ctrl-Z, nil where the view doesn't take them.
	stops terminal.StopSource
	// hushed is the terminal set to echo nothing typed at it while a block
	// is drawn and its keys aren't read; nil where it isn't.
	hushed terminal.Hushing
}

// display is the display a view draws on to w: the live region where
// stdout is a terminal, which draws its block only while the terminal has
// room for one; the rows alone in colour where it's a dumb one; and plain
// text at the flow's widest where it's none. The keys are read where stdin
// is a terminal too, and the process is in its foreground.
func (c commands) display(w io.Writer) display {
	getenv := c.getenv()
	screen := c.deps.Screen
	tty := c.onTerminal()
	pal := ink.Palette{Depth: ink.DepthOf(getenv, tty)}
	if !tty {
		return display{out: flow.NewLines(w, pal), screen: func() flow.Screen { return flow.Screen{Width: flow.MostWidth} }}
	}
	dumb := getenv("TERM") == "dumb"
	d := display{screen: c.screenNow(), stops: screen.TakeStops()}
	if c.deps.Terminals.Stdin {
		d.keys = openKeys(screen, asked(dumb, pal))
	}
	if pal.Depth != ink.DepthNone {
		var background func() (ink.RGB, bool)
		if d.keys != nil {
			background = d.keys.Background
		}
		pal.Shade = shade(getenv, background)
		if background != nil {
			if bg, ok := background(); ok {
				pal = pal.WithBand(bg)
			}
		}
	}
	if dumb {
		d.out = flow.NewLines(w, pal)
	} else {
		d.out = flow.NewRegion(w, pal, func() int { return d.screen().Width })
		d.w, d.pal = w, pal
	}
	return d
}

// screenNow reads the terminal's size, and whether the process is in its
// foreground, each time it's called.
func (c commands) screenNow() func() flow.Screen {
	return func() flow.Screen {
		cols, rows := c.deps.Screen.Size()
		return flow.Screen{Width: cols, Height: rows, Background: !c.deps.Screen.Foreground()}
	}
}

// asked is what a terminal is asked while its keys are read: nothing where
// it's dumb; its attributes alone, as each question's fence, where it
// shows no colour; and its background too otherwise.
func asked(dumb bool, pal ink.Palette) terminal.Ask {
	switch {
	case dumb:
		return terminal.AskNothing
	case pal.Depth == ink.DepthNone:
		return terminal.AskAttributes
	}
	return terminal.AskBackground
}

// openKeys is the keys typed at screen, nil where they can't be read, as in
// a background job: the view goes on without them.
func openKeys(screen Screen, ask terminal.Ask) terminal.KeySource {
	keys, err := screen.OpenKeys(ask)
	if err != nil {
		return nil
	}
	return keys
}

// shade is the terminal's shade: as its background answered, where it was
// asked, else as COLORFGBG says, else dark.
func shade(getenv func(string) string, background func() (ink.RGB, bool)) ink.Shade {
	if background != nil {
		if bg, ok := background(); ok {
			return ink.ShadeOf(bg)
		}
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

// keyboard is the keys and Ctrl-Z as a view reads them, none of either
// where it doesn't take them.
func (d display) keyboard() flow.Keyboard {
	var kb flow.Keyboard
	var keys terminal.Pauser
	switch {
	case d.keys != nil:
		kb.Keys, kb.Fence, keys = d.keys.C(), d.keys.Fence, d.keys
	case d.hushed != nil:
		keys = d.hushed
	}
	if keys != nil {
		kb.Back = keys.Back
	}
	if d.stops != nil {
		kb.Stops = d.stops.C()
		kb.Suspend = func() error { return d.stops.Suspend(keys) }
	}
	return kb
}

// close puts the terminal back as the display found it, and hands Ctrl-Z
// back.
func (d display) close() error {
	if d.stops != nil {
		defer d.stops.Release()
	}
	var err error
	if d.hushed != nil {
		err = d.hushed.Close()
	}
	if d.keys != nil {
		err = errors.Join(err, d.keys.Close())
	}
	return err
}

// husher is a Screen whose input can be hushed, as terminal.Screen's can.
type husher interface {
	Hush() terminal.Hushing
}

// hush hushes the terminal's input, where stdin is the terminal and it can
// be hushed: nil where it isn't.
func (c commands) hush() terminal.Hushing {
	if h, ok := c.deps.Screen.(husher); ok && c.deps.Terminals.Stdin {
		return h.Hush()
	}
	return nil
}

// onDisplay runs show on d, a display opened to w, with ctx ended too by a
// hangup or a terminate signal for the display's whole life, which
// detaches whatever view is up (4.8.7); the terminal is put back after.
// Where a signal ended it, a terminal hung up takes nothing back, which is
// no failure of the command.
func (c commands) onDisplay(ctx context.Context, w io.Writer, show func(ctx context.Context, d display) error) (err error) {
	ctx, stop := c.terminable(ctx)
	defer stop()
	d := c.display(w)
	defer func() {
		if cerr := d.close(); err == nil && ctx.Err() == nil {
			err = cerr
		}
	}()
	return show(ctx, d)
}

// view draws run in a display of its own, as the command that started it
// or watch with its code does, and is the command's exit.
func (c commands) view(cmd *cobra.Command, r runs.Repo, run *record.Run) error {
	return c.viewAs(cmd, r, run, viewing{via: seam.ViaTerminal})
}

// viewAs draws run in a display of its own, as v says, and is the
// command's exit.
func (c commands) viewAs(cmd *cobra.Command, r runs.Repo, run *record.Run, v viewing) error {
	v.warn = cmd.ErrOrStderr()
	return c.onDisplay(cmd.Context(), cmd.OutOrStdout(), func(ctx context.Context, d display) error {
		return c.viewOn(ctx, d, r, run, v)
	})
}

// viewOn draws run on d, as v says, and is the command's exit. A view
// that can't start erases the block left drawn on d, as one that ends
// does.
func (c commands) viewOn(ctx context.Context, d display, r runs.Repo, run *record.Run, v viewing) error {
	end, err := c.follow(ctx, r, run, d, v)
	if err != nil {
		_ = d.out.Close() // err is what's told
		return err
	}
	return c.ended(context.WithoutCancel(ctx), r, run, end)
}

// viewing is how a run's view draws it: below another run's view, as
// watch has it once that run ends; from the summary of round from, ending
// once the run is approved, as approve has it; where the person's answers
// come from; and where a warning goes once the view is closed, nil for
// nowhere.
type viewing struct {
	below     bool
	from      int
	approving bool
	via       seam.Via
	warn      io.Writer
}

// follow draws run on d from its first event until its view ends.
func (c commands) follow(ctx context.Context, r runs.Repo, run *record.Run, d display, v viewing) (flow.Ending, error) {
	st, err := runs.State(ctx, run)
	if err != nil {
		return flow.EndGone, within(r, err)
	}
	ctx, stop := context.WithCancel(ctx)
	events, done := followed(ctx, run)
	defer done()
	defer stop()
	f := flow.Follower{
		View: flow.NewView(flow.Options{Zone: c.deps.Now().Location(), Target: r.Target, Run: st.RunStarted,
			Below: v.below, KeysUnread: d.keys == nil, Now: c.deps.Now, From: v.from, Approving: v.approving}),
		Out:      d.out,
		Screen:   d.screen,
		Now:      c.deps.Now,
		Keyboard: d.keyboard(),
		Cancel:   c.cancelling(run),
	}
	var (
		mu       sync.Mutex
		warnings []warning
	)
	warn := func(w warning) {
		mu.Lock()
		defer mu.Unlock()
		warnings = append(warnings, w)
	}
	f.Answer, f.SignIn = c.answering(run, v.via, warn), c.signingIn(run, warn)
	end, err := f.Run(ctx, events)
	for _, w := range warnings {
		if v.warn != nil {
			// A failed write to stderr has nowhere left to go.
			_, _ = fmt.Fprintf(v.warn, "terrace: %s: %s\n", w.what(), message(w.err, c.deps.Now().Location()))
		}
	}
	if err != nil {
		return end, within(r, err)
	}
	return end, nil
}

// ended is the command's exit once its view of run ends as end: as the
// run's state says where it closed, or waits on a person the view can't
// ask, 4 for the click or the sign-in and 0 for a plan's offer; and 0
// where the person detached, left the offer standing, or approved the
// question approve asked, whatever the run has done since (3.5).
func (c commands) ended(ctx context.Context, r runs.Repo, run *record.Run, end flow.Ending) error {
	switch end {
	case flow.EndWaits, flow.EndClosed:
		st, err := runs.State(ctx, run)
		if err != nil {
			return within(r, err)
		}
		return exit(endStatus(st))
	case flow.EndDetached, flow.EndLeft, flow.EndApproved, flow.EndGone:
	}
	return nil
}

// answering is how a view lands the person's answer on run: from via, as
// whoever runs the command, and is the entry it landed as, as landed has
// it. A failure the record reported beside it, of a write that took,
// goes to warn, as the view goes on (9.3.5).
func (c commands) answering(run *record.Run, via seam.Via, warn func(warning)) func(context.Context, seam.Question, flow.Answer) (*seam.Entry, error) {
	return func(ctx context.Context, q seam.Question, a flow.Answer) (*seam.Entry, error) {
		by := c.deps.Terminals.by()
		var (
			st  record.RunState
			err error
		)
		switch a {
		case flow.AnswerApprove:
			st, err = run.Approve(ctx, q, by, via)
		case flow.AnswerReject:
			st, err = run.Reject(ctx, q, by, via)
		case flow.AnswerNone, flow.AnswerLeave:
			return nil, nil
		}
		entry, beside, failed := outcome(st, err, q, by)
		if beside != nil {
			warn(*beside)
		}
		return entry, failed
	}
}

// outcome is what an answer to q by by came to, given the state and the
// error the record gave it: the entry it landed as, as landed has it; the
// failure the record reported beside it, nil for none, where the view goes
// on; and the failure that ends the view, nil for none.
func outcome(st record.RunState, err error, q seam.Question, by seam.By) (*seam.Entry, *warning, error) {
	entry, failed := landed(st, err, q, by)
	_, held := errors.AsType[*flow.HeldError](failed)
	recorded, ok := errors.AsType[*record.RecordedError](err)
	if !ok || failed != nil && !held {
		return entry, nil, failed
	}
	return entry, &warning{err: recorded, answer: answers(recorded.Entry, q, by)}, failed
}

// landed is the entry an answer to q by by landed as, given the state
// and the error the record gave it. A refusal comes first: an answer that
// lost to another settles that one, as the record has it; a question gone,
// or an approval nothing can give, lands nothing, the run's own events
// saying what did; and another run holding the units of an offer taken is
// a *flow.HeldError, the offer standing. Otherwise it's this answer, which
// took where the record's error, if any, is a *record.RecordedError of it.
func landed(st record.RunState, err error, q seam.Question, by seam.By) (*seam.Entry, error) {
	if lost, ok := errors.AsType[*record.NotWaitingError](err); ok {
		if lost.Answered == nil {
			return nil, nil
		}
		return answerEntry(*lost.Answered), nil
	}
	if _, ok := errors.AsType[*record.SignInMissingError](err); ok {
		return nil, nil
	}
	if overlap, ok := errors.AsType[*record.OverlapError](err); ok {
		return nil, &flow.HeldError{By: overlap.Run.Code}
	}
	if recorded, ok := errors.AsType[*record.RecordedError](err); ok && answers(recorded.Entry, q, by) {
		return &recorded.Entry, nil
	}
	if err != nil {
		return nil, err
	}
	return answerEntry(*st.Answer), nil
}

// answers reports whether e is the answer to q by by.
func answers(e seam.Entry, q seam.Question, by seam.By) bool {
	a, ok := e.Event.(seam.Answered)
	return ok && a.Question == q && a.By == by
}

// answerEntry is answer a as the record's entry of it.
func answerEntry(a record.Answer) *seam.Entry {
	return &seam.Entry{Time: a.At, Event: a.Answered}
}

// warning is a failure the record reported beside an answer, and whether
// it followed that answer's own write.
type warning struct {
	err    error
	answer bool
}

// what is what the warning says happened: the answer saved, where the
// failure followed its write, and else the run's record saved, an event
// of the run's own written before the failure.
func (w warning) what() string {
	if w.answer {
		return "your answer is saved, but something after it failed"
	}
	return "the run's record is saved, but something after it failed"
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

// followable is a run whose record a view follows, as *record.Run is.
type followable interface {
	Code() seam.Code
	Dir() string
	Follow(ctx context.Context) iter.Seq2[record.Followed, error]
}

// followed gives run's events on a channel until ctx ends, and done waits
// for the goroutine reading them once ctx has. A panic reading the record
// comes as its error, so the view still puts the terminal back.
func followed(ctx context.Context, run followable) (<-chan flow.Event, func()) {
	c := make(chan flow.Event)
	var wg sync.WaitGroup
	wg.Go(func() {
		defer close(c)
		defer func() {
			if p := recover(); p != nil {
				err := &record.UnreadableError{Code: run.Code(), Dir: run.Dir(), Err: fmt.Errorf("%v", p)}
				select {
				case c <- flow.Event{Err: err}:
				case <-ctx.Done():
				}
			}
		}()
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
		Short: "Watch a run as it happens, or wait for the next one",
		Args:  takes(0, 1, "", "takes at most a run's code"),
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
func (c commands) watchRepo(cmd *cobra.Command, r runs.Repo) error {
	return c.onDisplay(cmd.Context(), cmd.OutOrStdout(), func(ctx context.Context, d display) error {
		for followed := false; ctx.Err() == nil; followed = true {
			code, found, err := watched(ctx, r.Store)
			if err != nil {
				return within(r, err)
			}
			below := followed
			if !found {
				if code, found, err = c.idle(ctx, r, d, followed); err != nil || !found {
					return err
				}
				below = true
			}
			run, err := r.Store.Run(code)
			if err != nil {
				return within(r, err)
			}
			end, err := c.follow(ctx, r, run, d, viewing{below: below, via: seam.ViaTerminal})
			if err != nil {
				return err
			}
			if end != flow.EndClosed {
				return c.ended(context.WithoutCancel(ctx), r, run, end)
			}
		}
		return nil
	})
}

// idle waits for the repo's next run, below the view of the one it
// followed where it did, and is it, false where the person stopped the
// wait.
func (c commands) idle(ctx context.Context, r runs.Repo, d display, below bool) (seam.Code, bool, error) {
	all, err := r.Store.List(ctx)
	if err != nil {
		return "", false, within(r, err)
	}
	w := flow.Waiter{
		Idle:     flow.Idle{Repo: c.homed(r.Root), Since: c.deps.Now(), Last: lastRun(all, r), Zone: c.deps.Now().Location(), Below: below},
		Out:      d.out,
		Screen:   d.screen,
		Now:      c.deps.Now,
		Keyboard: d.keyboard(),
		Next:     func(ctx context.Context) (seam.Code, bool, error) { return watched(ctx, r.Store) },
	}
	code, found, err := w.Run(ctx)
	if err != nil {
		return "", false, within(r, err)
	}
	return code, found, nil
}

// homed is folder as people read it: under the home folder, from ~.
func (c commands) homed(folder string) string {
	return homed(folder, c.getenv()("HOME"))
}

// homed is folder as people read it: under home, from ~, and as it is
// where home is empty.
func homed(folder, home string) string {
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
	l := &flow.LastRun{
		Code: last.Code, Verb: last.Verb, Target: r.Target(last.Target), State: last.State, At: last.EndedAt,
		ExpiresAt: last.ExpiresAt, SignInMissing: last.SignInMissing, Held: last.Held != nil, Applies: last.Applies(),
	}
	if last.State == seam.StateExpired {
		l.Lapse = last.Lapse()
	}
	return l
}
