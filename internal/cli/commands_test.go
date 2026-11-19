package cli_test

import (
	"encoding/json/v2"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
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

// 7.6.7, 7.S8: an address more than one unit changes is refused, naming
// the units, each a next step by the unit's name.
func TestShowRefusesAnAddressInSeveralUnits(t *testing.T) {
	w := newWorld(t)
	w.waiting(seam.NeedClick)

	code, _, stderr := w.terrace("show", "k7f2", "terraform_data.whole")

	const want = "terrace: terraform_data.whole is in 2 of run k7f2's units: name the unit before it\n" +
		"\n" +
		"next\n" +
		"  the one in platform/vpc\n" +
		"    terrace show k7f2 platform/vpc terraform_data.whole\n" +
		"  the one in api/database\n" +
		"    terrace show k7f2 api/database terraform_data.whole\n"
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

// 9.3: a note that took, though what followed its write failed, is
// attached: note says so and exits 0, so the agent attaches it once, and
// says on stderr what failed after.
func TestANoteThatTookIsAttachedThoughWhatFollowedFailed(t *testing.T) {
	w := newWorld(t)
	run := w.start(started(config.VerbPlan))
	if err := os.Chmod(run.Dir(), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(run.Dir(), 0o700) })

	code, stdout, stderr := w.terrace("note", "k7f2", "the replacement is expected")

	if want := "✓ note attached to k7f2 at 14:00 · it shows in watch and at approval\n"; code != 0 || stdout != want {
		t.Errorf("terrace note = %d, %q; want 0 and %q", code, stdout, want)
	}
	if !strings.HasPrefix(stderr, "terrace: the note is attached, but the record reported a failure beside it: ") || !strings.Contains(stderr, "permission denied") {
		t.Errorf("terrace note's stderr = %q, want what failed after the note", stderr)
	}
	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	if notes := slices.DeleteFunc(entries, func(e seam.Entry) bool { return e.Event.Type() != seam.TypeNoteAttached }); len(notes) != 1 {
		t.Errorf("the record holds %d notes, want the one", len(notes))
	}
}

func TestNoteRefusesNoText(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan))

	if code, _, stderr := w.terrace("note", "k7f2", "  "); code != 2 || stderr != "terrace: a note needs its text\n" {
		t.Errorf("terrace note with no text = %d, %q; want 2", code, stderr)
	}
}

// 13.2.4: this terrace approves nothing, in a terminal or not: approve
// refuses as a later terrace's, the same in both, and exits 3.
func TestApproveApprovesNothing(t *testing.T) {
	tests := []struct {
		name      string
		terminals cli.Terminals
	}{
		{"with no terminal", cli.Terminals{}},
		{"in a terminal", cli.Terminals{Stdin: true, Stdout: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.terminals = tt.terminals
			run := w.waiting(seam.NeedClick)

			code, _, stderr := w.terrace("approve", "k7f2")

			const want = "terrace: approve isn't built yet, in a terminal or for the agent: nothing is approved\n"
			if code != 3 || stderr != want {
				t.Errorf("terrace approve = %d, %q; want 3 and %q", code, stderr, want)
			}
			if st, err := run.State(t.Context()); err != nil || st.State != seam.StateWaiting {
				t.Errorf("the run after approve = %s, %v, want still waiting", st.State, err)
			}
		})
	}
}

// refusalKind is the kind of the error document stdout holds.
func refusalKind(t *testing.T, stdout string) errkind.Kind {
	t.Helper()
	var got struct {
		Error struct {
			Kind errkind.Kind `json:"kind"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%q isn't an error document: %v", stdout, err)
	}
	return got.Error.Kind
}

// 7.6.7: with two arguments after the code, the first names a unit, and
// only a unit.
func TestShowRefusesANonUnitBeforeAnAddress(t *testing.T) {
	w := newWorld(t)
	w.waiting(seam.NeedClick)

	code, _, stderr := w.terrace("show", "k7f2", "bogus", "terraform_data.whole")

	const want = "terrace: \"bogus\" is no unit of run k7f2: before an address, only a unit fits\n"
	if code != 2 || stderr != want {
		t.Errorf("terrace show k7f2 bogus terraform_data.whole = %d, %q; want 2 and %q", code, stderr, want)
	}
}

// 9.3: a run carries its notes, whether it has planned or not.
func TestARunCarriesItsNotes(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan), seam.NoteAttached{Text: "planning the vpc first"})

	_, stdout, _ := w.terrace("show", "k7f2", "--json")

	var got struct {
		Notes []struct {
			Text string `json:"text"`
		} `json:"notes"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || len(got.Notes) != 1 || got.Notes[0].Text != "planning the vpc first" {
		t.Errorf("terrace show --json = %q, %v; want the run's note", stdout, err)
	}
}

// 2.1.3: a next step's target is written from the folder the command runs
// in, as the person would type it there: from "./" where it would read as a
// flag.
func TestNextStepsAreWrittenFromTheFolderTheCommandRunsIn(t *testing.T) {
	tests := []struct {
		cwd, target, want string
	}{
		{root, "acme-prod/production", "terrace apply acme-prod/production --affected"},
		{root + "/acme-prod/production", "acme-prod/production", "terrace apply . --affected"},
		{root + "/acme-prod", "acme-prod/production", "terrace apply production --affected"},
		{root + "/acme-staging", "acme-prod/production", "terrace apply ../acme-prod/production --affected"},
		{root + "/acme-prod", "acme-prod/-blue", "terrace apply ./-blue --affected"},
	}
	for _, tt := range tests {
		t.Run(tt.cwd+" "+tt.target, func(t *testing.T) {
			w := newWorld(t)
			ev := started(config.VerbApply)
			ev.Target = path(tt.target)
			ev.Flags.Affected = true
			w.start(ev, seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, Next: []seam.Step{
				{Kind: seam.StepKindLog, Command: "terrace show k7f2 --log"},
				{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production --affected"},
			}})
			w.cwd = tt.cwd

			_, stdout, _ := w.terrace("show", "k7f2", "--json")

			var got struct {
				Next []struct {
					Command string `json:"command"`
				} `json:"next"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil || len(got.Next) != 2 {
				t.Fatalf("terrace show --json = %q, %v", stdout, err)
			}
			if got.Next[0].Command != "terrace show k7f2 --log" || got.Next[1].Command != tt.want {
				t.Errorf("next from %s = %+v, want the log, then %q", tt.cwd, got.Next, tt.want)
			}
		})
	}
}

// 2.1.3, 3.4.16: a refusal's next steps are written from the folder the
// command runs in too, in text as in JSON.
func TestARefusalsNextStepsAreWrittenFromTheFolderTheCommandRunsIn(t *testing.T) {
	w := newWorld(t)
	w.cwd = root + "/acme-prod"
	w.launcher.err = &config.ProfilesError{Conflicts: []config.ProfileConflict{{
		Phase: config.PhaseApply,
		Needs: []config.ProfileNeed{
			{Account: "acme-prod", Profile: "acme-prod-apply", Units: []unit.Path{vpc, database}},
			{Account: "acme-staging", Profile: "acme-staging-apply", Units: []unit.Path{path("acme-staging/staging/api/database")}},
		},
	}}}

	_, _, stderr := w.terrace("apply", "..")

	const want = "\nnext\n" +
		"  acme-prod's units on their own\n    terrace apply production\n" +
		"  acme-staging's units on their own\n    terrace apply ../acme-staging/staging/api/database\n"
	if !strings.HasSuffix(stderr, want) {
		t.Errorf("terrace apply from acme-prod = %q, want it to end %q", stderr, want)
	}
}

// 3.4.1: bytes a run's process wrote to its stderr that aren't UTF-8 read
// as U+FFFD, a run of them as one, so the run, and the day's list with it,
// still prints as JSON.
func TestARunsStderrPrintsAsJSONWhateverItsBytes(t *testing.T) {
	w := newWorld(t)
	run, lease, err := w.store.Start(t.Context(), started(config.VerbApply), record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	said, err := run.StderrFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := said.WriteString("panic: open /tmp/\xff\xfe: no such file\n"); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(said.Close(), lease.Close()); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := w.terrace("runs", "--json")

	var got struct {
		Runs []struct {
			StoppedSaid []string `json:"stopped_said"`
		} `json:"runs"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != 0 || len(got.Runs) != 1 {
		t.Fatalf("terrace runs --json = %d, %q, %q, %v; want the run", code, stdout, stderr, err)
	}
	if want := []string{"panic: open /tmp/\uFFFD: no such file"}; !slices.Equal(got.Runs[0].StoppedSaid, want) {
		t.Errorf("the run's stopped_said = %q, want %q", got.Runs[0].StoppedSaid, want)
	}
}

// 3.5.2: what this terrace can't read in the run's own files is a failure
// to read it, not a refusal before a start: a kept plan JSON it can't read
// exits 1.
func TestAPlanItCantReadIsAFailure(t *testing.T) {
	w := newWorld(t)
	run := w.waiting(seam.NeedClick)
	if err := run.SavePlanJSON(1, database, []byte(`{"format_version": "9.0"`)); err != nil {
		t.Fatal(err)
	}

	code, stdout, _ := w.terrace("show", "k7f2", "api/database", "terraform_data.whole", "--json")

	if kind := refusalKind(t, stdout); code != 1 || kind != errkind.KindVersion {
		t.Errorf("terrace show <address> = %d, kind %q; want 1, version", code, kind)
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
