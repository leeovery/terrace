package cli_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// setUp puts the world's repo on disk, its Claude Code settings holding
// terrace's ask rules and hook, as terrace claude writes them.
func (w *world) setUp() {
	w.t.Helper()
	w.root = w.t.TempDir()
	w.cwd = w.root
	c, err := claudecode.Setup{Root: w.root, Skill: guide.Skill()}.Changes()
	if err != nil {
		w.t.Fatal(err)
	}
	if err := c.Write(); err != nil {
		w.t.Fatal(err)
	}
}

// planned is a plan of vpc and database whose offer stands, at its first
// question, for need.
func (w *world) planned(need seam.Need) *record.Run {
	w.t.Helper()
	run := w.start(started(config.VerbPlan))
	w.append(run,
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: need, Units: changes()},
		seam.ApprovalWaiting{Round: 1, Needs: need, ExpiresAt: epoch.Add(time.Hour)},
	)
	return run
}

// changes are a change of each of vpc and database.
func changes() []seam.UnitChanges {
	return []seam.UnitChanges{
		{Unit: vpc, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_vpc.main"}}},
		{Unit: database, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_db_instance.main"}}},
	}
}

// atRoundTwo is an apply whose first question was approved in the person's
// terminal, now at round 2's question.
func (w *world) atRoundTwo() *record.Run {
	w.t.Helper()
	run := w.waiting(seam.NeedClick)
	if _, err := run.Approve(w.t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		w.t.Fatal(err)
	}
	w.append(run,
		seam.ApplyStarted{Round: 1},
		seam.RoundFinished{Round: 1, Applied: []unit.Path{vpc}, Waiting: []seam.UnitWait{{Unit: database, Reason: seam.WaitReasonOutputChange, From: []unit.Path{vpc}}}},
		seam.Summary{Round: 2, Rounds: 2, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick, Units: changes()[1:]},
		seam.ApprovalWaiting{Round: 2, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)},
	)
	return run
}

// stateOf is the run as it stands.
func stateOf(t *testing.T, run *record.Run) record.RunState {
	t.Helper()
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// 5.4.2, 5.4.3, 5.S2, 3.3.2: the agent's approve, after the person's Yes
// on Claude Code's prompt, lands the click as the person's, through the
// prompt, and tells the agent the run is applying: where stdin and stdout
// aren't both terminals, approve can't ask, so it's the agent's.
func TestApproveFromThePromptLandsTheClick(t *testing.T) {
	tests := []struct {
		name      string
		terminals cli.Terminals
	}{
		{"with no terminal", cli.Terminals{}},
		{"with stdout alone a terminal", cli.Terminals{Stdout: true}},
		{"with stdin alone a terminal", cli.Terminals{Stdin: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			w.terminals, w.screen = tt.terminals, &screen{cols: 108, rows: 40}
			run := w.waiting(seam.NeedClick)

			code, stdout, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

			if want := "approved; k7f2 goes on to apply: terrace watch k7f2\n"; code != 0 || stdout != want || stderr != "" {
				t.Errorf("terrace approve = %d, %q, %q; want 0 and %q", code, stdout, stderr, want)
			}
			st := stateOf(t, run)
			want := seam.Answered{Question: q1, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaPrompt}
			if st.State != seam.StateApplying || st.Answer == nil || st.Answer.Answered != want {
				t.Errorf("the run once approved = %s, %+v; want applying, answered %+v", st.State, st.Answer, want)
			}
		})
	}
}

// 5.4.3, 5.5.3, 5.S10: approved, a run that needs the delete sign-in
// waits for it in the user's terminal; approve says so, with no link or
// code, and exits 4.
func TestApproveFromThePromptLeavesTheSignInToTheUser(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.waiting(seam.NeedClickAndSignin)

	code, stdout, _ := w.terrace("approve", "k7f2", "--question", "r1q1")

	if want := "approved; k7f2 now waits for the user's delete sign-in, which they give in their own terminal: terrace watch k7f2\n"; code != 4 || stdout != want {
		t.Errorf("terrace approve = %d, %q; want 4 and %q", code, stdout, want)
	}
	if st := stateOf(t, run); st.State != seam.StateSigningIn {
		t.Errorf("the run once approved = %s, want signing_in", st.State)
	}
}

// 5.1.6: a Yes on a run whose delete sign-in wasn't set up when it
// started approves nothing: approve says how to set it up and plan again,
// and exits 3, the run still waiting.
func TestApproveFromThePromptOfARunNothingCanApprove(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	sum := fullSummary()
	run := w.start(started(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt, SignInMissing: true})

	code, stdout, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

	const want = "terrace: run k7f2 can't be approved: it needs a delete sign-in, and none was set up when it started\n" +
		"\nnext\n  see how to set up a delete sign-in\n    terrace accounts\n  then plan it again\n    terrace apply acme-prod/production\n"
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace approve = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
	}
	if st := stateOf(t, run); st.State != seam.StateWaiting || st.Answer != nil {
		t.Errorf("the run after approve = %s, %+v; want still waiting, unanswered", st.State, st.Answer)
	}
}

// 4.7.9, 5.S21: approve takes a plan's offer that stands.
func TestApproveFromThePromptTakesAPlansOffer(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.planned(seam.NeedClick)

	code, stdout, _ := w.terrace("approve", "k7f2", "--question", "r1q1")

	if want := "approved; k7f2 goes on to apply: terrace watch k7f2\n"; code != 0 || stdout != want {
		t.Errorf("terrace approve = %d, %q; want 0 and %q", code, stdout, want)
	}
	if st := stateOf(t, run); st.State != seam.StateApplying || !st.OfferTaken {
		t.Errorf("the plan once approved = %s, offer taken %v; want applying, its offer taken", st.State, st.OfferTaken)
	}
}

// 5.4.5, 5.S19: with no terminal, approve refuses in a repo whose
// settings lack terrace's ask rules and hook, each it lacks on a line of
// its own, naming terrace claude, and approves nothing.
func TestApproveRefusesARepoNotSetUp(t *testing.T) {
	w := newWorld(t)
	w.root = t.TempDir()
	run := w.waiting(seam.NeedClick)

	code, stdout, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

	want := "terrace: Claude Code isn't set up for terrace in this repo: .claude/settings.json is missing terrace's ask rules and hook, " +
		"which make the agent ask you before it approves, so the agent can't approve runs through Claude Code\n" +
		"  ask rule  Bash(terrace approve *)\n" +
		"  ask rule  Edit(/terrace.hcl)\n" +
		"  ask rule  Edit(/.claude/settings.json)\n" +
		"  ask rule  Edit(/.claude/settings.local.json)\n" +
		"  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails\n" +
		"\nnext\n  add terrace's ask rules and hook to the repo's Claude Code settings\n    terrace claude\n"
	if code != 3 || stdout != "" || stderr != want {
		t.Errorf("terrace approve = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
	}
	if st := stateOf(t, run); st.State != seam.StateWaiting {
		t.Errorf("the run after approve = %s, want still waiting", st.State)
	}
}

// 5.4.5, 9.4.3: a timeout on terrace's hook in the repo's own settings,
// which terrace claude resolves by making the hook block where it fails,
// refuses approve with no terminal as the item it adds, naming terrace
// claude.
func TestApproveRefusesATimeoutClaudeResolvesNamingClaude(t *testing.T) {
	w := newWorld(t)
	w.root = t.TempDir()
	writeFile(t, filepath.Join(w.root, ".claude", "settings.json"), `{"permissions": {"ask": ["Bash(terrace approve *)", "Edit(/terrace.hcl)", `+
		`"Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]}, "hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", `+
		`"hooks": [{"type": "command", "command": "terrace hook || exit 2", "timeout": 30}]}]}}`)
	w.waiting(seam.NeedClick)

	code, _, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

	want := "terrace: Claude Code isn't set up for terrace in this repo: .claude/settings.json is missing some of terrace's ask rules and hook, " +
		"which make the agent ask you before it approves, so the agent can't approve runs through Claude Code\n" +
		"  hook      PreToolUse on Bash and Monitor: terrace hook || exit 2, blocking where it fails\n" +
		"\nnext\n  add terrace's ask rules and hook to the repo's Claude Code settings\n    terrace claude\n"
	if code != 3 || stderr != want {
		t.Errorf("terrace approve = %d, %q; want 3 and %q", code, stderr, want)
	}
}

// 5.4.5: with no terminal, approve refuses in a repo whose settings, the
// person's own for it, or theirs for every project, undo the hook, naming
// a file in the repo or its git work tree from the folder it runs in and
// any other in full, and approves nothing.
func TestApproveRefusesARepoWhoseSettingsUndoTheHook(t *testing.T) {
	tests := []struct {
		name string
		file func(w *world) string
		// shown is the file as the refusal names it, empty for its full path.
		shown    string
		settings string
		want     string
	}{
		{"every hook off", (*world).localSettings, ".claude/settings.local.json", `{"disableAllHooks": true}`,
			" turns off every hook (disableAllHooks), terrace's included, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"every hook off, run from a folder below the root", (*world).localSettingsFromBelow, "../.claude/settings.local.json", `{"disableAllHooks": true}`,
			" turns off every hook (disableAllHooks), terrace's included, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"every hook off in the git top's own settings", (*world).topSettings, "../.claude/settings.local.json", `{"disableAllHooks": true}`,
			" turns off every hook (disableAllHooks), terrace's included, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"every hook off in the main checkout's own settings", (*world).mainSettings, "", `{"disableAllHooks": true}`,
			" turns off every hook (disableAllHooks), terrace's included, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"every hook off for every project", (*world).userSettings, "", `{"disableAllHooks": true}`,
			" turns off every hook (disableAllHooks), terrace's included, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"the project's hooks kept from running", (*world).managedSettings, "", `{"allowManagedHooksOnly": true}`,
			" runs only the managed settings' hooks (allowManagedHooksOnly), not terrace's, so the agent can't approve runs through Claude Code: remove that setting\n"},
		{"a timeout on terrace's hook", (*world).localSettings, ".claude/settings.local.json", `{"hooks": {"PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "timeout": 1}]}]}}`,
			" has a timeout at /hooks/PreToolUse/0/hooks/0/timeout, which lets Claude Code run the command unchecked once it passes, so the agent can't approve runs through Claude Code: remove that setting\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			file := tt.file(w)
			writeFile(t, file, tt.settings)
			run := w.waiting(seam.NeedClick)

			code, stdout, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

			shown := tt.shown
			if shown == "" {
				shown = file
			}
			want := "terrace: " + shown + tt.want
			if code != 3 || stdout != "" || stderr != want {
				t.Errorf("terrace approve = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
			}
			if st := stateOf(t, run); st.State != seam.StateWaiting {
				t.Errorf("the run after approve = %s, want still waiting", st.State)
			}
		})
	}
}

// 5.4.7: with no terminal, an approve names the question the hook pinned
// on what passed Claude Code's prompt; one that names none didn't pass it,
// and approves nothing.
func TestApproveRefusesAnApproveThatNamesNoQuestion(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.waiting(seam.NeedClick)

	code, _, stderr := w.terrace("approve", "k7f2")

	want := "terrace: terrace approve k7f2 didn't come through Claude Code's prompt, so it approves nothing: " +
		"the user approves by saying Yes when Claude Code asks about terrace approve k7f2, or by running it in their own terminal\n" +
		"\nnext\n  run it as the whole command line, so Claude Code asks the user\n    terrace approve k7f2\n"
	if code != 2 || stderr != want {
		t.Errorf("terrace approve = %d, %q; want 2 and %q", code, stderr, want)
	}
	if st := stateOf(t, run); st.State != seam.StateWaiting {
		t.Errorf("the run after approve = %s, want still waiting", st.State)
	}
}

func TestApproveRefusesAQuestionNamedOtherwise(t *testing.T) {
	for _, q := range []string{"1", "r1", "r0q1", "r1q0", "r1q1x", "r01q1", " r1q1"} {
		t.Run(q, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			w.waiting(seam.NeedClick)

			code, _, stderr := w.terrace("approve", "k7f2", "--question", q)

			want := fmt.Sprintf("terrace: --question %q isn't a question: they look like r1q1, and only terrace's hook writes them\n", q)
			if code != 2 || stderr != want {
				t.Errorf("terrace approve --question %q = %d, %q; want 2 and %q", q, code, stderr, want)
			}
		})
	}
}

// 5.4.7: a Yes given for a question that has gone approves nothing;
// terrace says so, and its next step asks again.
func TestApproveOfAGoneQuestionApprovesNothing(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.atRoundTwo()

	code, _, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

	want := "terrace: run k7f2 was already approved at 14:00, and it now waits for approval of round 2's plan (units that needed round 1 applied first)\n" +
		"\nnext\n  ask the user to approve its new plan\n    terrace approve k7f2\n"
	if code != 1 || stderr != want {
		t.Errorf("terrace approve = %d, %q; want 1 and %q", code, stderr, want)
	}
	if st := stateOf(t, run); st.State != seam.StateWaiting || st.Question != (seam.Question{Round: 2, Seq: 2}) {
		t.Errorf("the run after approve = %s at %+v, want still waiting at round 2's question", st.State, st.Question)
	}
}

// 5.4.6, 5.4.7, 4.4.8: approve on a run with nothing to approve says what
// it's doing, or how and when it ended, or how the question it was given
// against was answered; on one that asks another question now, its next
// step asks again. It exits 1, as not_waiting does.
func TestApproveSaysWhyItApprovesNothing(t *testing.T) {
	tests := []struct {
		name string
		// asked is the question the approve names.
		asked   string
		arrange func(t *testing.T, w *world)
		want    string
	}{
		{name: "a question already approved", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			w.clock.set(epoch.Add(5 * time.Minute))
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, want: "terrace: run k7f2 was already approved at 14:05, and it's applying\n"},
		{name: "a question approved, then expired", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.clock.set(epoch.Add(2 * time.Hour))
		}, want: "terrace: run k7f2 has already ended: expired at 15:00, approved, not applied\n"},
		{name: "a question approved, then expired waiting for the delete sign-in", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClickAndSignin)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.clock.set(epoch.Add(2 * time.Hour))
		}, want: "terrace: run k7f2 has already ended: expired at 15:00, waiting for the delete sign-in\n"},
		{name: "a question already rejected", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, want: "terrace: the user already rejected run k7f2 at 14:00\n"},
		{name: "a run that's planning", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			w.start(started(config.VerbApply))
		}, want: "terrace: run k7f2 has nothing to approve: it's planning\n"},
		{name: "a question whose run has ended since", asked: "r1q1", arrange: func(t *testing.T, w *world) {
			run := w.atRoundTwo()
			if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaCancel); err != nil {
				t.Fatal(err)
			}
		}, want: "terrace: run k7f2 was already approved at 14:00, and it has ended: cancelled at 14:00\n"},
		{name: "a question the run never asked", asked: "r1q3", arrange: func(t *testing.T, w *world) {
			w.atRoundTwo()
		}, want: "terrace: run k7f2 has moved on since the user was asked, so nothing is approved: it now waits for approval of round 2's plan (units that needed round 1 applied first)\n" +
			"\nnext\n  ask the user to approve its new plan\n    terrace approve k7f2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			tt.arrange(t, w)

			code, _, stderr := w.terrace("approve", "k7f2", "--question", tt.asked)

			if code != 1 || stderr != tt.want {
				t.Errorf("terrace approve = %d, %q; want 1 and %q", code, stderr, tt.want)
			}
		})
	}
}

// 4.4.5, 4.4.6: a Yes given after the plan expired approves nothing, and
// starts a new run of the same verb, target and flags, by whoever started
// the expired run, which plans and asks again. approve exits 5, as the
// run ended.
func TestApproveAfterTheExpiryPlansAgain(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.waiting(seam.NeedClick)
	w.clock.set(epoch.Add(2 * time.Hour))

	code, stdout, _ := w.terrace("approve", "k7f2", "--question", "r1q1")

	want := "run k7f2's plan expired at 15:00, before the Yes, so nothing was approved; planning it again as run b6m3\n\nnext\n  watch the run\n    terrace watch b6m3\n"
	if code != 5 || stdout != want {
		t.Errorf("terrace approve = %d, %q; want 5 and %q", code, stdout, want)
	}
	if st := stateOf(t, run); st.State != seam.StateExpired {
		t.Errorf("the run approved late = %s, want expired", st.State)
	}
	asked := w.launcher.asked
	if len(asked) != 1 || asked[0].Verb != config.VerbApply || asked[0].Target != w.root+"/acme-prod/production" || asked[0].By != seam.ByAgent {
		t.Errorf("the runs started = %+v; want an apply of acme-prod/production by the agent", asked)
	}
}

func TestApproveAfterTheExpirySaysWhyItDidntPlanAgain(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	w.waiting(seam.NeedClick)
	w.clock.set(epoch.Add(2 * time.Hour))
	w.launcher.err = &record.OverlapError{Run: record.RunState{RunStarted: seam.RunStarted{Code: "u3k9"}, State: seam.StateApplying}}

	code, _, stderr := w.terrace("approve", "k7f2", "--question", "r1q1")

	want := "terrace: run k7f2's plan expired at 15:00, so nothing was approved, and planning it again failed: " +
		"this run can't start: run u3k9 is using some of the same units, and it's applying\n" +
		"\nnext\n  watch run u3k9\n    terrace watch u3k9\n  cancel it, once its running units finish\n    terrace cancel u3k9\n"
	if code != 3 || stderr != want {
		t.Errorf("terrace approve = %d, %q; want 3 and %q", code, stderr, want)
	}
}

func (w *world) localSettings() string {
	return filepath.Join(w.root, ".claude", "settings.local.json")
}

// localSettingsFromBelow is localSettings, with the command run from a
// folder below the root.
func (w *world) localSettingsFromBelow() string {
	w.cwd = filepath.Join(w.root, "acme-prod")
	return w.localSettings()
}

func (w *world) userSettings() string { return w.claude.User }

// topSettings puts the repo below the top of its git work tree, and is
// the top's own settings.
func (w *world) topSettings() string {
	w.gitTop = filepath.Dir(w.root)
	return filepath.Join(w.gitTop, ".claude", "settings.local.json")
}

// mainSettings puts the repo in a linked worktree, and is its main
// checkout's own settings.
func (w *world) mainSettings() string {
	w.gitTop = w.root
	w.mainTop = filepath.Join(filepath.Dir(w.root), "main")
	return filepath.Join(w.mainTop, ".claude", "settings.local.json")
}

func (w *world) managedSettings() string { return w.claude.Managed }

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}
