package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"iter"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// startedOn is a run of verb on target over one unit, in a tier where
// apply and destroy need a person.
func startedOn(verb config.Verb, target string) seam.RunStarted {
	u := path(target + "/platform/vpc")
	return seam.RunStarted{
		Verb: verb, Target: path(target), By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		Units:  []seam.Unit{{Path: u, Name: "platform/vpc"}}, Count: 1,
	}
}

// asked is what a run records as it plans and asks, its plan expiring at
// expires: an apply waits for a person, a plan's offer stands.
func asked(ev seam.RunStarted, expires time.Time) []seam.Event {
	u := ev.Units[0].Path
	return []seam.Event{
		seam.UnitStarted{Unit: u, Phase: seam.PhasePlan, Round: 1},
		seam.UnitPlanned{Unit: u, Round: 1, Duration: 3 * time.Second},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: expires, Needs: seam.NeedClick, Unchanged: []unit.Path{u}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: expires},
	}
}

// startAsked starts a run of ev that has planned and asks, expiring at
// expires.
func (w *world) startAsked(ev seam.RunStarted, expires time.Time) *record.Run {
	w.t.Helper()
	return w.start(ev, asked(ev, expires)...)
}

// 3.1.8, 4.7.10: watch with no code follows the run waiting on a person
// whose plan expires first, over every other run waiting, running, or
// holding a plan's offer.
func TestWatchFollowsTheRunWhosePlanExpiresFirst(t *testing.T) {
	w := newWorld(t)
	w.startAsked(startedOn(config.VerbApply, "acme-prod/production"), epoch.Add(2*time.Hour))
	w.startAsked(startedOn(config.VerbApply, "acme-staging/staging"), epoch.Add(time.Hour))
	planning := startedOn(config.VerbPlan, "acme-shared/shared")
	w.start(planning, seam.UnitStarted{Unit: planning.Units[0].Path, Phase: seam.PhasePlan, Round: 1})
	w.startAsked(startedOn(config.VerbPlan, "acme-prod/production/api"), epoch.Add(30*time.Minute))

	code, out, _ := w.terrace("watch")

	if code != 4 || !strings.Contains(out, "b6m3 waits") {
		t.Errorf("terrace watch = %d,\n%s\nwant 4, b6m3 followed to its question, as its plan expires first", code, out)
	}
	for _, other := range []string{"k7f2", "u3k9", "h3w8"} {
		if strings.Contains(out, other) {
			t.Errorf("terrace watch showed %s:\n%s\nwant b6m3 alone", other, out)
		}
	}
}

// seenOut is a command's stdout that says when it has printed text.
type seenOut struct {
	mu   sync.Mutex
	b    bytes.Buffer
	text string
	seen chan struct{}
	once sync.Once
}

func (o *seenOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, err := o.b.Write(p)
	if strings.Contains(o.b.String(), o.text) {
		o.once.Do(func() { close(o.seen) })
	}
	return n, err
}

func (o *seenOut) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// 3.1.8, 4.7.10: with no run waiting, watch follows the newest run going,
// never a plan's offer however new; once it ends, watch goes on to the
// next, a blank row between the one's close and the next's header.
func TestWatchFollowsTheRunGoingThenTheNext(t *testing.T) {
	w := newWorld(t)
	planning := startedOn(config.VerbPlan, "acme-shared/shared")
	first := w.start(planning, seam.UnitStarted{Unit: planning.Units[0].Path, Phase: seam.PhasePlan, Round: 1})
	w.clock.set(epoch.Add(time.Minute))
	w.startAsked(startedOn(config.VerbPlan, "acme-prod/production/api"), epoch.Add(time.Hour))
	out := &seenOut{text: "terrace ─ plan acme-shared/shared", seen: make(chan struct{})}
	alongside(t, func() {
		select {
		case <-out.seen:
		case <-t.Context().Done():
			return
		}
		w.startAsked(startedOn(config.VerbApply, "acme-staging/staging"), epoch.Add(time.Hour))
		w.append(first,
			seam.UnitPlanned{Unit: planning.Units[0].Path, Round: 1, Duration: 3 * time.Second},
			seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)

	code := cli.Execute(t.Context(), root, []string{"watch"}, cli.Shower{Stderr: io.Discard, Zone: zone})

	got := out.String()
	if code != 4 || !strings.Contains(got, "✓ k7f2 planned") || !strings.Contains(got, "u3k9 waits") || strings.Contains(got, "b6m3") {
		t.Errorf("terrace watch = %d,\n%s\nwant 4, k7f2 followed to its close, then u3k9 to its question, never b6m3's offer", code, got)
	}
	lines := strings.Split(got, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, " terrace ─ apply acme-staging/staging") && (i == 0 || lines[i-1] != "") {
			t.Errorf("u3k9's header follows %q, want a blank row between it and k7f2's close:\n%s", lines[max(i-1, 0)], got)
		}
	}
}

// panicking is a run whose record panics as it's read.
type panicking struct{}

func (panicking) Code() seam.Code { return "k7f2" }
func (panicking) Dir() string     { return "/state/runs/k7f2" }
func (panicking) Follow(context.Context) iter.Seq2[record.Followed, error] {
	return func(func(record.Followed, error) bool) { panic("a record read past its end") }
}

// A panic reading a run's record reaches the view as the record's error,
// so the view ends and puts the terminal back, rather than the process
// dying with the terminal left as the view set it.
func TestAPanicReadingTheRecordComesAsItsError(t *testing.T) {
	events, done := cli.Followed(t.Context(), panicking{})
	defer done()
	ev := <-events
	if _, unreadable := errors.AsType[*record.UnreadableError](ev.Err); !unreadable || !strings.Contains(ev.Err.Error(), "a record read past its end") {
		t.Errorf("the event's error is %v, want the panic as the record unreadable", ev.Err)
	}
	if _, open := <-events; open {
		t.Error("the events went on after the panic, want them closed")
	}
}

// Once watch has waited, the run it finds draws below its header, a blank
// row between.
func TestWatchDrawsTheRunItWaitedForBelowItsHeader(t *testing.T) {
	w := newWorld(t)
	out := &seenOut{text: "terrace ─ watch", seen: make(chan struct{})}
	alongside(t, func() {
		select {
		case <-out.seen:
		case <-t.Context().Done():
			return
		}
		w.startAsked(startedOn(config.VerbApply, "acme-staging/staging"), epoch.Add(time.Hour))
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)

	code := cli.Execute(t.Context(), root, []string{"watch"}, cli.Shower{Stderr: io.Discard, Zone: zone})

	got := out.String()
	lines := strings.Split(got, "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, " terrace ─ apply") })
	if code != 4 || i < 1 || lines[i-1] != "" {
		t.Errorf("terrace watch = %d,\n%s\nwant 4, the run found below watch's header, a blank row between", code, got)
	}
}
