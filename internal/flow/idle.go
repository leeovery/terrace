package flow

import (
	"context"
	"errors"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// Idle is watch with no run to follow: it waits for the next run in the
// repo, until Ctrl-C (design/terminal-ui.md, "Per command", idle-*).
type Idle struct {
	// Repo is the repo's root as people read it, ~/infra.
	Repo string
	// Since is when it began waiting.
	Since time.Time
	// Last is the repo's last run, nil where it has none.
	Last *LastRun
	Zone *time.Location
	// Below is whether it draws below a run's view, as watch does once the
	// run it followed ends: a blank row comes between.
	Below bool
}

// LastRun is a run as idle names it: its code, verb and target, and how and
// when it ended, or where it stands.
type LastRun struct {
	Code   seam.Code
	Verb   config.Verb
	Target string
	State  seam.State
	// At is when it ended, zero for a run that hasn't.
	At time.Time
	// ExpiresAt is when the plan it asks about, or holds, expires, and
	// SignInMissing whether that plan needs a delete sign-in none was set
	// up for, so it can't be approved.
	ExpiresAt     time.Time
	SignInMissing bool
	// Held is whether its approval is held for the apply login, which is
	// logged out.
	Held bool
	// Applies is whether it applies: an apply or a destroy, or a plan whose
	// plan was taken to apply.
	Applies bool
	// Lapse is how far its round had come, where it expired.
	Lapse seam.Lapse
}

// RunTimes word a last run's times: when it ended, and when its plan
// expires.
type RunTimes struct {
	Ended, Expires func(time.Time) string
}

// Groups are the last run as a line names it, in lines room cells wide:
// its code, its verb and target, and how it stands, worded with times. A
// target too long for a line is cut from its start.
func (l LastRun) Groups(room int, times RunTimes) [][]ink.Span {
	m, _ := RunMark(l.State)
	verb := string(l.Verb)
	target := ink.CutPath(ink.Verbatim(l.Target), room-ink.Width(verb)-1)
	groups := [][]ink.Span{
		{ink.S("last run", ink.Faint), ink.S(" ", ink.Plain), ink.S(string(l.Code), ink.Bold)},
		{ink.S(verb+" "+target, ink.Plain)},
	}
	for i, part := range l.stands(times) {
		g := []ink.Span{ink.S(part, ink.Plain)}
		if i == 0 {
			g = append([]ink.Span{ink.S(m.Text+" ", m.Pen)}, g...)
		}
		groups = append(groups, g)
	}
	return groups
}

// stands is how the last run stands, in parts: a run that waits on a
// person, what it waits for and what comes next, since the record has no
// time of its own for where it stands; one under way, what it's doing; and
// one that ended, how and when, a run done by what it did and one expired
// with how far its round had come.
func (l LastRun) stands(times RunTimes) []string {
	expires := "plan expires " + times.Expires(l.ExpiresAt)
	const missing = "can't be approved: no delete sign-in was set up"
	switch l.State {
	case seam.StatePlanned:
		if l.SignInMissing {
			return []string{"planned", missing}
		}
		return []string{"planned", "can still be applied until " + times.Expires(l.ExpiresAt)}
	case seam.StateWaiting:
		if l.Held {
			return []string{"approved", "apply login logged out", expires}
		}
		if l.SignInMissing {
			return []string{missing, expires}
		}
		return []string{"waiting for approval", expires}
	case seam.StateSigningIn:
		return []string{"waiting for your delete sign-in", expires}
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling:
		_, word := RunMark(l.State)
		return []string{word}
	case seam.StateDone:
		return []string{doneWord(l.Verb, l.Applies) + " " + times.Ended(l.At)}
	case seam.StateExpired:
		return Expired(times.Ended(l.At), l.Lapse)
	case seam.StateFailed, seam.StateCancelled, seam.StateRejected:
	}
	_, word := RunMark(l.State)
	return []string{word + " " + times.Ended(l.At)}
}

// doneWord is what a run of verb did, once it's done, where applies says
// whether it applied: an apply or a destroy, or a plan taken to apply.
func doneWord(verb config.Verb, applies bool) string {
	switch {
	case verb == config.VerbDestroy:
		return "destroyed"
	case applies:
		return "applied"
	}
	return "planned"
}

// idleKeys are watch's keys while it waits.
var idleKeys = []key{{"ctrl-c", "stop watching"}}

// Header is watch's header, which settles once.
func (i Idle) Header(width int) []ink.Row {
	s := newSheet(formAt(width))
	if i.Below {
		s.gap(1)
	}
	s.header([]ink.Span{ink.S("watch", ink.Bold)}, []ink.Span{ink.S(ink.Verbatim(i.Repo), ink.Faint)})
	return s.done()
}

// Block is what's live while watch waits, at t: the spinner and what it
// waits for, the time it's waited, the last run, and its key.
func (i Idle) Block(screen Screen, t Tick) []ink.Row {
	s := newSheet(formAt(screen.Width))
	s.gap(1)
	row := s.line()
	sp := Spin(t.Frame)
	row.Put(1, sp.Text, sp.Pen)
	const waiting = "waiting for the next run in "
	waited := Elapsed(t.Now.Sub(i.Since))
	repo := ink.CutPath(ink.Verbatim(i.Repo), s.f.end()-ink.Width(waited)-2-3-ink.Width(waiting))
	row.Put(3, waiting+repo, ink.Plain)
	row.Right(s.f.end(), ink.S(waited, ink.Faint))
	s.next()
	if l := i.Last; l != nil {
		ended := func(at time.Time) string { return Clock(at, i.zone()) }
		expires := func(at time.Time) string { return ClockOn(at, t.Now, i.zone()) }
		s.groups(3, l.Groups(s.f.end()-3, RunTimes{Ended: ended, Expires: expires}))
	}
	s.gap(1)
	s.keyLine(idleKeys)
	rows := s.done()
	if limit := screen.cap(); len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return rows
}

func (i Idle) zone() *time.Location {
	if i.Zone == nil {
		return time.UTC
	}
	return i.Zone
}

// RunMark is a run's mark by where it stands, and the word for it.
func RunMark(st seam.State) (ink.Span, string) {
	switch st {
	case seam.StateDone:
		return markApplied, "done"
	case seam.StateFailed:
		return ink.S("✗", ink.RedPen), "failed"
	case seam.StateExpired:
		return ink.S("◷", ink.Faint), "expired"
	case seam.StateCancelled:
		return ink.S("■", ink.Faint), "cancelled"
	case seam.StateRejected:
		return ink.S("■", ink.Faint), "rejected"
	case seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn:
		return ink.S("?", ink.YellowBold), "waiting"
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling:
	}
	return ink.S("⠋", ink.AccentPen), string(st)
}

// pollEvery is how often watch, waiting, looks for the next run.
const pollEvery = time.Second

// Waiter draws watch waiting for the next run, until Next finds one, the
// person presses Ctrl-C, or ctx ends.
type Waiter struct {
	Idle     Idle
	Out      Output
	Screen   func() Screen
	Now      func() time.Time
	Keyboard Keyboard
	// Next is the next run to follow, false where there's none yet.
	Next func(ctx context.Context) (seam.Code, bool, error)
}

// Run waits, and is the run found, false where the wait was stopped. The
// block is erased however it ends; the header stays.
func (w *Waiter) Run(ctx context.Context) (code seam.Code, found bool, err error) {
	defer func() {
		if cerr := w.Out.Close(); err == nil {
			err = cerr
		}
	}()
	if err := w.Out.Draw(w.Idle.Header(w.Screen().Width), w.block()); err != nil {
		return "", false, err
	}
	tick := time.NewTicker(SpinnerFrame)
	defer tick.Stop()
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", false, nil
		case k := <-w.Keyboard.Keys:
			if k.Kind == terminal.KeyCtrlC {
				return "", false, nil
			}
		case <-w.Keyboard.Stops:
			err := suspend(w.Out, w.Keyboard)
			switch {
			case errors.Is(err, terminal.ErrHungUp) || ctx.Err() != nil:
				return "", false, nil
			case err != nil:
				return "", false, err
			}
			// A window closed while the process was stopped can still read
			// as a terminal, and fail the write instead: a hangup too.
			if err := w.Out.Draw(nil, w.block()); err != nil {
				return "", false, nil
			}
			continue
		case <-poll.C:
			code, ok, err := w.Next(ctx)
			if err != nil || ok {
				return code, ok, err
			}
		case <-tick.C:
			if _, err := w.Keyboard.back(); err != nil {
				return "", false, err
			}
		}
		if err := w.Out.Draw(nil, w.block()); err != nil {
			return "", false, err
		}
	}
}

// block is watch's block now, none where the terminal has no room for one.
func (w *Waiter) block() []ink.Row {
	screen := w.Screen()
	if !w.Out.Live() || !screen.Roomy() {
		return nil
	}
	now := w.Now()
	return w.Idle.Block(screen, Tick{Now: now, Frame: FrameAt(now)})
}

// FrameAt is the spinner's frame at now: every spinner on screen, in every
// view, shows the same one.
func FrameAt(now time.Time) int { return int(now.UnixMilli() / SpinnerFrame.Milliseconds()) }
