package cli_test

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// approving runs terrace approve k7f2 in a terminal in w, pressing key once
// its question is drawn, then, standing in for the run's process, landing
// closed once the answer is in, where closed has events; it's its exit
// status and stdout.
func approving(t *testing.T, w *world, run *record.Run, key rune, closed ...seam.Event) (int, string) {
	t.Helper()
	scr := &screen{cols: 108, rows: 40}
	w.screen, w.terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
	w.env = map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}
	out := &drawnOut{shown: make(chan struct{})}
	alongside(t, func() {
		select {
		case <-out.shown:
		case <-t.Context().Done():
			return
		}
		select {
		case scr.keys.c <- terminal.Key{Kind: terminal.KeyRune, Rune: key, At: w.clock.Now().Add(time.Second)}:
		case <-t.Context().Done():
			return
		}
		if len(closed) == 0 {
			return
		}
		for {
			st, err := run.State(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			if st.Answer != nil {
				break
			}
			select {
			case <-time.After(5 * time.Millisecond):
			case <-t.Context().Done():
				return
			}
		}
		for _, ev := range closed {
			if _, _, err := run.Append(t.Context(), ev); err != nil {
				t.Errorf("Append(%s) error = %v", ev.Type(), err)
			}
		}
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)
	code := cli.Execute(t.Context(), root, []string{"approve", "k7f2"}, cli.Shower{Stderr: io.Discard, Zone: zone})
	return code, out.String()
}

// 5.4.1: approve, run by the person in a terminal, prints the run's summary
// under its own header and asks its question; a lands the click from
// approve, and a click-only run ends on how to follow it, exiting 0.
func TestApproveInATerminalAsksAndEndsOnHowToFollow(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)

	code, out := approving(t, w, run, 'a')

	if code != 0 {
		t.Errorf("terrace approve = %d, want 0", code)
	}
	for _, want := range []string{"terrace ─ apply acme-prod/production", "destroyed or replaced", "approved", "follow the apply", "terrace watch k7f2"} {
		if !strings.Contains(out, want) {
			t.Errorf("terrace approve wrote no %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "started ") {
		t.Errorf("terrace approve drew the run before its summary:\n%s", out)
	}
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.State != seam.StateApplying || st.Answer == nil || st.Answer.Answered.Via != seam.ViaApprove || st.Answer.Answered.By != seam.ByYou {
		t.Errorf("the run after approve = %s, %+v; want applying, approved by you from approve", st.State, st.Answer)
	}
}

// 5.2.4: r at approve's question rejects the run, which closes as
// rejected, and approve exits as the run ended (3.5.6).
func TestApproveInATerminalRejectsWithR(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)

	code, out := approving(t, w, run, 'r', seam.RunFinished{End: seam.StateRejected, Round: 1, Rounds: 1, Duration: time.Minute})

	if code != 5 || !strings.Contains(out, "rejected") {
		t.Errorf("terrace approve = %d,\n%s\nwant 5 and the run rejected", code, out)
	}
	if st, err := run.State(t.Context()); err != nil || st.State != seam.StateRejected {
		t.Errorf("the run after approve = %s, %v; want rejected", st.State, err)
	}
}

// 5.4.6: approve on a run that's neither waiting for the click nor holding
// a plan's offer approves nothing, and says what the run is doing.
func TestApproveInATerminalRefusesARunNotWaiting(t *testing.T) {
	w := newWorld(t)
	w.screen, w.terminals = &screen{cols: 108, rows: 40}, cli.Terminals{Stdin: true, Stdout: true}
	w.start(started(config.VerbApply))

	code, _, stderr := w.terrace("approve", "k7f2")

	if code != 1 || !strings.Contains(stderr, "run k7f2 isn't waiting: it's planning") {
		t.Errorf("terrace approve = %d, %q; want 1 and what the run is doing", code, stderr)
	}
}
