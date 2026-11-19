package cli_test

import (
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// 3.3.4, 3.4.3, 3.S1: with --json, a start returns the run at once, its
// code, state and watch command given, and exits 0.
func TestStartReturnsTheRunAtOnce(t *testing.T) {
	w := newWorld(t)

	code, stdout, stderr := w.terrace("apply", "acme-prod/production", "--with-deps", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace apply --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "start.json", stdout)
	in := w.launcher.asked[0]
	if in.Verb != config.VerbApply || in.Target != "acme-prod/production" || in.Cwd != "/srv/infra" || !in.Flags.WithDeps {
		t.Errorf("the launcher was asked %+v, want an apply of acme-prod/production --with-deps from /srv/infra", in)
	}
}

// 13.2.4: without --json, until the terminal views come, a command prints
// one plain line: the run's code and state, and its watch command.
func TestStartPrintsOnePlainLine(t *testing.T) {
	w := newWorld(t)

	code, stdout, _ := w.terrace("plan", "acme-prod/production")

	if want := "k7f2 planning · terrace watch k7f2\n"; code != 0 || stdout != want {
		t.Errorf("terrace plan = %d, %q; want 0 and %q", code, stdout, want)
	}
}

// 4.1.7: a run started with no terminal on stdin and stdout is the
// agent's; one started with a terminal on either is the person's.
func TestStartRunsAsTheAgentWithNoTerminal(t *testing.T) {
	tests := []struct {
		name      string
		terminals cli.Terminals
		want      seam.By
	}{
		{"no terminal", cli.Terminals{}, seam.ByAgent},
		{"a terminal on stdin", cli.Terminals{Stdin: true}, seam.ByYou},
		{"a terminal on stdout", cli.Terminals{Stdout: true}, seam.ByYou},
		{"terminals on both", cli.Terminals{Stdin: true, Stdout: true}, seam.ByYou},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.terminals = tt.terminals

			w.terrace("plan", ".", "--json")

			if got := w.launcher.asked[0].By; got != tt.want {
				t.Errorf("the run started as %s, want %s", got, tt.want)
			}
		})
	}
}

// 3.4.6, 3.4.7, 3.4.12, 3.S6: show returns the run with its summary, a
// unit's resources with the attributes that change, or one resource with
// every attribute, a sensitive one with no value and the secret nowhere.
func TestShowGivesTheRunAUnitOrOneResource(t *testing.T) {
	tests := []struct {
		name, golden string
		args         []string
	}{
		{"the run", "show-run.json", []string{"show", "k7f2", "--json"}},
		{"a unit by its name", "show-unit.json", []string{"show", "k7f2", "api/database", "--json"}},
		{"a resource in a unit", "show-resource.json", []string{"show", "k7f2", "api/database", "terraform_data.whole", "--json"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			run := w.waiting(seam.NeedClick)
			w.append(run, seam.NoteAttached{Text: "two replacements, both expected"})

			code, stdout, stderr := w.terrace(tt.args...)

			if code != 0 || stderr != "" {
				t.Errorf("terrace %q = %d, stderr %q; want 0", tt.args, code, stderr)
			}
			if strings.Contains(stdout, "SECOND-SECRET-b2") {
				t.Errorf("terrace %q printed the plan's secret", tt.args)
			}
			golden(t, tt.golden, stdout)
		})
	}
}

// 3.4.10, 3.4.18: once a run has ended, it carries its results and its next
// steps, each with its lead.
func TestShowGivesAnEndedRunsResultsAndNext(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	w.clock.set(epoch.Add(10 * time.Minute))
	w.append(run, seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}, seam.RunFinished{
		End: seam.StateFailed, Round: 1, Rounds: 1, Duration: 4 * time.Minute,
		Results: []seam.Result{
			{Unit: vpc, Outcome: seam.OutcomeApplied, Round: 1, Duration: 95 * time.Second, Applied: 2, Planned: 2},
			{Unit: database, Outcome: seam.OutcomeUnknown, Round: 1, Duration: 2500 * time.Millisecond, Planned: 2,
				Diagnostic: []string{"Error: interrupted"}},
		},
		Next: []seam.Step{
			{Kind: seam.StepKindLog, Command: "terrace show k7f2 --log"},
			{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"},
		},
	})

	code, stdout, _ := w.terrace("show", "k7f2", "--json")

	if code != 0 {
		t.Errorf("terrace show --json = %d, want 0", code)
	}
	golden(t, "show-failed.json", stdout)
}

// 4.6.6: a run whose process has gone is closed as failed by whoever reads
// it, saying what it was doing.
func TestShowClosesARunWhoseProcessHasGone(t *testing.T) {
	w := newWorld(t)
	run, lease, err := w.store.Start(t.Context(), started(config.VerbApply), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	code, stdout, _ := w.terrace("show", string(run.Code()), "--json")

	var got struct {
		State        seam.State `json:"state"`
		StoppedWhile seam.State `json:"stopped_while"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != 0 {
		t.Fatalf("terrace show = %d, %q, %v", code, stdout, err)
	}
	if got.State != seam.StateFailed || got.StoppedWhile != seam.StatePlanning {
		t.Errorf("terrace show = %s, stopped while %s; want failed, stopped while planning", got.State, got.StoppedWhile)
	}
}

// 3.2.6, 3.S3: --log with --json is refused as a usage error whose next
// step is the plain --log, which prints the log.
func TestShowRefusesTheLogAsJSON(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan))

	code, stdout, _ := w.terrace("show", "k7f2", "--log", "--json")

	if code != 2 {
		t.Errorf("terrace show --log --json = %d, want 2", code)
	}
	golden(t, "error-log.json", stdout)
}

// 7.6.7: an address more than one unit changes is refused, naming the
// units, each a next step.
func TestShowRefusesAnAddressInSeveralUnits(t *testing.T) {
	w := newWorld(t)
	w.waiting(seam.NeedClick)

	code, _, stderr := w.terrace("show", "k7f2", "terraform_data.whole")

	const want = "terrace: terraform_data.whole is in 2 of run k7f2's units: name the unit before it\n" +
		"\n" +
		"next\n" +
		"  the one in platform/vpc\n" +
		"    terrace show k7f2 acme-prod/production/platform/vpc terraform_data.whole\n" +
		"  the one in api/database\n" +
		"    terrace show k7f2 acme-prod/production/api/database terraform_data.whole\n"
	if code != 2 || stderr != want {
		t.Errorf("terrace show k7f2 terraform_data.whole = %d, stderr %q; want 2 and %q", code, stderr, want)
	}
}

// 3.4.11: runs returns today's runs, newest first, each without its
// summary.
func TestRunsListsTodaysRuns(t *testing.T) {
	w := newWorld(t)
	w.clock.set(epoch.Add(-15 * time.Hour))
	w.start(started(config.VerbPlan))
	w.clock.set(epoch)
	w.waiting(seam.NeedClickAndSignin)
	w.clock.set(epoch.Add(time.Minute))
	w.start(started(config.VerbPlan))

	code, stdout, _ := w.terrace("runs", "--json")

	if code != 0 {
		t.Errorf("terrace runs --json = %d, want 0", code)
	}
	golden(t, "runs.json", stdout)
	if _, plain, _ := w.terrace("runs"); plain != "u3k9 planning · terrace watch u3k9\nb6m3 waiting · terrace watch b6m3\n" {
		t.Errorf("terrace runs = %q, want a line per run of today's", plain)
	}
}

// 9.3.2: note prints one line, the time in the local zone.
func TestNoteAttachesTheAgentsRead(t *testing.T) {
	w := newWorld(t)
	run := w.start(started(config.VerbPlan))

	code, stdout, _ := w.terrace("note", "k7f2", "the replacement is expected")

	if want := "✓ note attached to k7f2 at 14:00 · it shows in watch and at approval\n"; code != 0 || stdout != want {
		t.Errorf("terrace note = %d, %q; want 0 and %q", code, stdout, want)
	}
	if st, err := run.State(t.Context()); err != nil || len(st.Notes) != 1 || st.Notes[0].Text != "the replacement is expected" {
		t.Errorf("the run's notes = %+v, %v, want the note", st.Notes, err)
	}
}

func TestNoteRefusesNoText(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan))

	if code, _, stderr := w.terrace("note", "k7f2", "  "); code != 2 || stderr != "terrace: a note needs its text\n" {
		t.Errorf("terrace note with no text = %d, %q; want 2", code, stderr)
	}
}

// 5.4.5, 13.2.4: with no terminal, approve refuses, naming terrace setup,
// and approves nothing; nor, until the terminal question comes, does it in
// a terminal.
func TestApproveApprovesNothing(t *testing.T) {
	tests := []struct {
		name      string
		terminals cli.Terminals
		code      int
		stderr    string
	}{
		{"with no terminal", cli.Terminals{}, 3,
			"terrace: approve with no terminal needs terrace's ask rule and hook in this repo's .claude/settings.json, " +
				"so Claude Code asks the user first; nothing is approved\n\nnext\n  set this repo up for the agent\n    terrace setup\n"},
		{"in a terminal", cli.Terminals{Stdin: true, Stdout: true}, 2,
			"terrace: this terrace can't ask its question yet: nothing is approved\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.terminals = tt.terminals
			run := w.waiting(seam.NeedClick)

			code, _, stderr := w.terrace("approve", "k7f2")

			if code != tt.code || stderr != tt.stderr {
				t.Errorf("terrace approve = %d, %q; want %d and %q", code, stderr, tt.code, tt.stderr)
			}
			if st, err := run.State(t.Context()); err != nil || st.State != seam.StateWaiting {
				t.Errorf("the run after approve = %s, %v, want still waiting", st.State, err)
			}
		})
	}
}

// 3.5.3: a code no kept run has is a usage error.
func TestACodeNoRunHasIsNotFound(t *testing.T) {
	w := newWorld(t)

	code, stdout, _ := w.terrace("wait", "z9z9", "--json")

	if code != 2 {
		t.Errorf("terrace wait z9z9 --json = %d, want 2", code)
	}
	golden(t, "error-not-found.json", stdout)
}
