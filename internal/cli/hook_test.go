package cli_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/seam"
)

// hookOutput is the hook's decision, as Claude Code reads it.
type hookOutput struct {
	Decision struct {
		Event        string            `json:"hookEventName"`
		Permission   string            `json:"permissionDecision"`
		Reason       string            `json:"permissionDecisionReason"`
		UpdatedInput map[string]string `json:"updatedInput"`
	} `json:"hookSpecificOutput"`
}

// toolCall is the tool call Claude Code sends the hook for the shell's
// command line, from the world's folder, with every field it sends.
func (w *world) toolCall(command string) string {
	w.t.Helper()
	return w.callOf("Bash", command)
}

// callOf is the tool call Claude Code sends the hook for the command
// line of tool, a tool that runs one.
func (w *world) callOf(tool, command string) string {
	w.t.Helper()
	b, err := json.Marshal(map[string]any{
		"session_id": "4f1c2a9e", "transcript_path": "/tmp/transcript.jsonl", "cwd": w.cwd,
		"permission_mode": "auto", "hook_event_name": "PreToolUse", "tool_name": tool, "tool_use_id": "toolu_01",
		"tool_input": map[string]any{"command": command, "description": "Ask the user to approve the run"},
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

// hook runs terrace's hook on stdin, which must exit 0, and is its
// decision, nil where it printed none.
func (w *world) hook(stdin string) *hookOutput {
	w.t.Helper()
	w.stdin = stdin
	code, stdout, stderr := w.terrace("hook")
	if code != 0 || stderr != "" {
		w.t.Fatalf("terrace hook = %d, %q, %q; want 0", code, stdout, stderr)
	}
	if stdout == "" {
		return nil
	}
	var out hookOutput
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		w.t.Fatalf("terrace hook printed %q, not one JSON object: %v", stdout, err)
	}
	if out.Decision.Event != "PreToolUse" {
		w.t.Errorf("the hook's decision is for %q, want PreToolUse", out.Decision.Event)
	}
	return &out
}

// 5.3.4, 5.6.6, 7.7.4, 5.S7, 5.S21: for `terrace approve <code>` alone,
// the hook asks, with the run's one-line summary as the reason the person
// sees, its red flags by name and its amber ones counted; and it pins
// the question the run asks on the command the prompt runs, keeping the
// tool's other fields.
func TestHookAsksAboutAnApproveWithTheRunsOneLineSummary(t *testing.T) {
	tests := []struct {
		name       string
		arrange    func(w *world)
		wantReason string
	}{
		{"an apply waiting for the click", func(w *world) { w.waiting(seam.NeedClick) },
			"terrace k7f2: apply acme-prod/production (tier production) · Yes applies 4 changes across 2 units"},
		{"an apply waiting for the click and the sign-in", func(w *world) { w.waiting(seam.NeedClickAndSignin) },
			"terrace k7f2: apply acme-prod/production (tier production) · Yes applies 4 changes across 2 units; then your delete sign-in, in terrace watch k7f2"},
		{"a plan whose offer stands", func(w *world) { w.planned(seam.NeedClick) },
			"terrace k7f2: plan acme-prod/production (tier production) · Yes applies 2 changes across 2 units"},
		{"a destroy waiting", func(w *world) {
			run := w.start(started("destroy"))
			w.append(run,
				seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick,
					Units: []seam.UnitChanges{{Unit: vpc, Changes: []seam.Change{{Kind: seam.ChangeKindDestroy, Address: "aws_vpc.main"}}}}},
				seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)})
		}, "terrace k7f2: destroy acme-prod/production (tier production) · Yes destroys 1 resource in platform/vpc"},
		{"an apply with flags", func(w *world) {
			sum := fullSummary()
			w.start(started("apply"), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt})
		}, "terrace k7f2: apply acme-prod/production (tier production) · ✖ replaces aws_db_instance.main, which holds data · ✗ acme-prod/production/ops/alarms failed to plan · ▲ destroys 1 other resource · Yes applies 3 changes across 2 units; 2 resources will be destroyed; then your delete sign-in, in terrace watch k7f2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			tt.arrange(w)

			got := w.hook(w.toolCall("terrace approve k7f2"))

			wantInput := map[string]string{"command": "terrace approve k7f2 --question r1q1", "description": "Ask the user to approve the run"}
			if got == nil || got.Decision.Permission != "ask" || got.Decision.Reason != tt.wantReason || !equalInputs(got.Decision.UpdatedInput, wantInput) {
				t.Errorf("the hook's decision = %+v; want an ask, %q, on %v", got, tt.wantReason, wantInput)
			}
		})
	}
}

// 2.1.3: the one-line summary names the run's target from the repo's
// root, wherever the session runs.
func TestHookNamesTheTargetFromTheRoot(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	w.waiting(seam.NeedClick)
	w.cwd = filepath.Join(w.root, "acme-prod")

	got := w.hook(w.toolCall("terrace approve k7f2"))

	const want = "terrace k7f2: apply acme-prod/production (tier production) · Yes applies 4 changes across 2 units"
	if got == nil || got.Decision.Reason != want {
		t.Errorf("the hook's decision = %+v; want an ask, %q", got, want)
	}
}

func equalInputs(got, want map[string]string) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if got[k] != v {
			return false
		}
	}
	return true
}

// 5.4.7, 5.S2: the command the hook passes to the prompt approves the
// question the prompt showed, once the person says Yes.
func TestTheApproveTheHookPassesApprovesTheQuestionShown(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	run := w.waiting(seam.NeedClick)
	asked := w.hook(w.toolCall("terrace approve k7f2"))

	code, stdout, _ := w.terrace(strings.Fields(asked.Decision.UpdatedInput["command"])[1:]...)

	if want := "approved; k7f2 goes on to apply: terrace watch k7f2\n"; code != 0 || stdout != want {
		t.Errorf("terrace %s = %d, %q; want 0 and %q", asked.Decision.UpdatedInput["command"], code, stdout, want)
	}
	if st := stateOf(t, run); st.Answer == nil || st.Answer.Answered.Question != q1 || st.Answer.Answered.Via != seam.ViaPrompt {
		t.Errorf("the run's answer = %+v; want question 1 approved through the prompt", st.Answer)
	}
}

// 5.6.7, 5.S20: for an approve of a run with nothing to approve, the hook
// refuses before any prompt, in approve's own words, and starts nothing.
func TestHookRefusesAnApproveOfARunWithNothingToApprove(t *testing.T) {
	tests := []struct {
		name       string
		arrange    func(t *testing.T, w *world)
		wantReason string
	}{
		{name: "an expired run", arrange: func(t *testing.T, w *world) {
			w.waiting(seam.NeedClick)
			w.clock.set(epoch.Add(2 * time.Hour))
		}, wantReason: "run k7f2 has already ended: expired at 15:00, not approved"},
		{name: "a run approved, then expired", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.clock.set(epoch.Add(2 * time.Hour))
		}, wantReason: "run k7f2 has already ended: expired at 15:00, approved, not applied"},
		{name: "a run expired waiting for the sign-in", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClickAndSignin)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			w.clock.set(epoch.Add(2 * time.Hour))
		}, wantReason: "run k7f2 has already ended: expired at 15:00, waiting for the delete sign-in"},
		{name: "a run that's applying", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, wantReason: "run k7f2 has nothing to approve: it's applying"},
		{name: "a run whose click is held for a login", arrange: func(t *testing.T, w *world) {
			heldFor(t, w, "acme-prod-apply")
		}, wantReason: "run k7f2 is already approved: it waits for the user to log in to profile acme-prod-apply"},
		{name: "a run waiting for the sign-in", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClickAndSignin)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, wantReason: "run k7f2 is already approved: it waits for the user's delete sign-in, which they give in terrace watch k7f2"},
		{name: "no run", arrange: func(*testing.T, *world) {}, wantReason: "there's no run k7f2 in this repo (terrace keeps runs for 30 days)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.setUp()
			tt.arrange(t, w)

			got := w.hook(w.toolCall("terrace approve k7f2"))

			if got == nil || got.Decision.Permission != "deny" || got.Decision.Reason != tt.wantReason || got.Decision.UpdatedInput != nil {
				t.Errorf("the hook's decision = %+v; want a deny, %q", got, tt.wantReason)
			}
			if len(w.launcher.asked) != 0 {
				t.Errorf("the hook started %+v, want nothing", w.launcher.asked)
			}
		})
	}
}

// 5.1.6, decision 86: for an approve of a run whose delete sign-in wasn't
// set up when it started, which no approval can pass, the hook refuses
// before any prompt, says where to see how to set one up, and to plan
// again.
func TestHookRefusesAnApproveOfARunWithNoDeleteSignIn(t *testing.T) {
	w := newWorld(t)
	w.setUp()
	sum := fullSummary()
	w.start(started("apply"), sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt, SignInMissing: true})

	got := w.hook(w.toolCall("terrace approve k7f2"))

	const want = "run k7f2 can't be approved: it needs a delete sign-in, and none was set up when it started. " +
		"See how to set up a delete sign-in with terrace accounts, then plan it again with terrace apply acme-prod/production."
	if got == nil || got.Decision.Permission != "deny" || got.Decision.Reason != want || got.Decision.UpdatedInput != nil {
		t.Errorf("the hook's decision = %+v; want a deny, %q", got, want)
	}
}

// 5.6.2–5.6.5, 5.6.9, 5.6.10, 5.S14, 5.S15: the hook refuses a raw
// tool's write, approve in any other form, and a line it can't read, and
// says what to run instead.
func TestHookRefusesSayingWhatToRunInstead(t *testing.T) {
	tests := []struct {
		name, command, wantReason string
	}{
		{"approve under sh -c", `sh -c "terrace approve k7f2"`,
			"terrace approve has to be the whole command line, on its own, so Claude Code asks the user: run `terrace approve k7f2`."},
		{"approve by full path", "/opt/homebrew/bin/terrace approve k7f2",
			"terrace approve has to be the whole command line, on its own, so Claude Code asks the user: run `terrace approve k7f2`."},
		{"approve under mise exec", "mise exec -- terrace approve k7f2",
			"terrace approve has to be the whole command line, on its own, so Claude Code asks the user: run `terrace approve k7f2`."},
		{"approve naming no code", "terrace approve",
			"terrace approve has to be the whole command line, on its own, so Claude Code asks the user: run `terrace approve <code>`."},
		{"terragrunt's apply", "terragrunt run --all apply",
			"terrace refuses to let an apply run straight through `terragrunt`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."},
		{"a destroy", "tofu apply -destroy",
			"terrace refuses to let a destroy run straight through `tofu`: run `terrace destroy <target> --json`, which plans the destroy, asks the user where the tier needs it, and destroys."},
		{"a state removal", "tofu state rm aws_s3_bucket.logs",
			"terrace refuses to let a state removal run straight through `tofu`: imports, moves and removals go through OpenTofu's import, moved and removed blocks, applied with `terrace apply <target> --json`."},
		{"a state write of the user's", "terraform force-unlock 1234",
			"terrace refuses to let a `force-unlock` run straight through `terraform`, which writes state: ask the user to run it in their own terminal."},
		{"two refusals", "tofu apply; tofu taint aws_instance.web",
			"terrace refuses to let an apply run straight through `tofu`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies. " +
				"terrace refuses to let a `taint` run straight through `tofu`, which writes state: ask the user to run it in their own terminal."},
		{"a script piped to a shell", "echo 'tofu apply' | sh",
			"terrace's hook can't read this command line, so it refuses it: sh reads its script from a pipe. Write it as plain commands, with the tool's words literal."},
		{"a line that doesn't parse", "echo 'unterminated",
			"terrace's hook can't read this command line, so it refuses it: it doesn't parse as a shell's: 1:6: reached EOF without closing quote `'`. Write it as plain commands, with the tool's words literal."},
		{"a refresh", "tofu refresh",
			"terrace refuses to let a refresh run straight through `tofu`, which writes state: `terrace plan <target> --json` shows the drift, and `terrace apply <target> --json` takes it in."},
		{"a test", "tofu test",
			"terrace refuses to let a `test` run straight through `tofu`, which applies real resources: ask the user to run it in their own terminal."},
		{"terragrunt's apply-all", "terragrunt apply-all",
			"terrace refuses to let an apply run straight through `terragrunt`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."},
		{"terragrunt's destroy-all", "terragrunt destroy-all",
			"terrace refuses to let a destroy run straight through `terragrunt`: run `terrace destroy <target> --json`, which plans the destroy, asks the user where the tier needs it, and destroys."},
		{"a command named by a vowel", "tofu untaint aws_instance.web",
			"terrace refuses to let an `untaint` run straight through `tofu`, which writes state: ask the user to run it in their own terminal."},
		{"a workspace delete", "tofu workspace delete acme-staging",
			"terrace refuses to let a `workspace delete` run straight through `tofu`, which writes state: ask the user to run it in their own terminal."},
		{"approve given --question", "terrace approve k7f2 --question r1q1",
			"Only terrace's hook adds --question: run `terrace approve k7f2` on its own."},
		{"--question given a command that may be approve", `terrace --question r1q1 "$verb" k7f2`,
			"Only terrace's hook adds --question: run `terrace approve <code>` on its own."},
		{"--question given another command", "terrace show k7f2 --question r1q1",
			"Only terrace's hook adds --question: run the command without it."},
		{"a computed command", `"$tool" apply`,
			"terrace's hook can't read this command line, so it refuses it: a command's name is computed, so the hook can't tell what it runs. Write it as plain commands, with the tool's words literal."},
		{"a glob qualifier", "ls *(e:'tofu apply':)",
			"terrace's hook can't read this command line, so it refuses it: the word *(e:'tofu apply':) holds an extended glob, which zsh reads as a glob qualifier that may run a command. Write it as plain commands, with the tool's words literal."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)

			got := w.hook(w.toolCall(tt.command))

			if got == nil || got.Decision.Permission != "deny" || got.Decision.Reason != tt.wantReason {
				t.Errorf("the hook's decision on %q = %+v; want a deny, %q", tt.command, got, tt.wantReason)
			}
		})
	}
}

// Claude Code's Monitor runs shell commands too: the hook reads them as
// the shell's.
func TestHookReadsMonitorsCommands(t *testing.T) {
	w := newWorld(t)

	got := w.hook(w.callOf("Monitor", "tail -f plan.log; tofu apply"))

	const want = "terrace refuses to let an apply run straight through `tofu`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."
	if got == nil || got.Decision.Permission != "deny" || got.Decision.Reason != want {
		t.Errorf("the hook's decision = %+v; want a deny, %q", got, want)
	}
}

// Monitor's WebSocket runs no shell command: the hook leaves it be.
func TestHookLeavesMonitorsWebSocketBe(t *testing.T) {
	w := newWorld(t)

	got := w.hook(`{"tool_name": "Monitor", "tool_input": {"ws": {"url": "wss://example.com/events"}, "description": "watch events"}, "cwd": "/srv/infra"}`)

	if got != nil {
		t.Errorf("the hook's decision = %+v, want none", got)
	}
}

// 5.6.8: the hook reads a path from the folder the command runs in: the
// root's terrace.hcl is guarded, another folder's isn't.
func TestHookReadsPathsFromTheFolderItRunsIn(t *testing.T) {
	tests := []struct {
		name, cwd, line string
		wantAsk         bool
	}{
		{"asks for the root's from a folder below it", "/srv/infra/acme-prod", "cp /tmp/x.hcl ../terrace.hcl", true},
		{"lets a folder's own pass", "/srv/infra/acme-prod", "cp /tmp/x.hcl terrace.hcl", false},
		{"lets a copy into another of the repo's folders pass", "/srv/infra", "cp terrace.hcl live/terrace.hcl", false},
		{"lets a path out of the root pass", "/srv/infra", "cp x /tmp/infra/terrace.hcl", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.cwd = tt.cwd

			got := w.hook(w.toolCall(tt.line))

			if asked := got != nil && got.Decision.Permission == "ask"; asked != tt.wantAsk || !tt.wantAsk && got != nil {
				t.Errorf("the hook's decision = %+v; want an ask %v", got, tt.wantAsk)
			}
		})
	}
}

// mayWrite is the reason of the hook's ask about writes to the file
// named, and mayWriteAll about writes to the files listed.
func mayWrite(name string) string {
	return "This command may change " + name + ", which sets what needs your approval, so terrace asks you first."
}

func mayWriteAll(listed string) string {
	return "This command may change " + listed + ", which set what needs your approval, so terrace asks you first."
}

// 5.6.8: the hook asks git what a git command writes, from the folder the
// line runs in, each question as git answers it, and asks the person only
// where git names a guarded file, or can't tell.
func TestHookAsksGitWhatAGitCommandWrites(t *testing.T) {
	tests := []struct {
		name, line string
		git        fakeGit
		want       string
	}{
		{"asks where a switch's move names one", "git switch main",
			fakeGit{named: map[string][]string{"diff HEAD..main": {"terrace.hcl"}}}, mayWrite("terrace.hcl")},
		{"leaves it be where git names none", "git switch main", fakeGit{}, ""},
		{"asks where the changes a hard reset discards name one", "git reset --hard",
			fakeGit{named: map[string][]string{"changed HEAD": {".claude/settings.json"}}}, mayWrite(".claude/settings.json")},
		{"asks where a checkout's operand is a commit whose move names one", "git checkout main",
			fakeGit{commits: map[string]bool{"main": true}, named: map[string][]string{"diff HEAD..main": {"terrace.hcl"}}}, mayWrite("terrace.hcl")},
		{"leaves a checkout of a file git tracks be", "git checkout README.md",
			fakeGit{tracked: map[string]bool{"README.md": true}}, ""},
		{"asks about every tracked guarded file where a checkout's operand is neither", "git checkout feature",
			fakeGit{}, mayWriteAll("terrace.hcl and .claude/settings.json")},
		{"asks where a stash -u takes an untracked one", "git stash -u",
			fakeGit{named: map[string][]string{"untracked": {".claude/settings.local.json"}}}, mayWrite(".claude/settings.local.json")},
		{"asks where a stash pop puts an untracked one back", "git stash pop",
			fakeGit{commits: map[string]bool{"stash@{0}^3": true}, named: map[string][]string{"tree stash@{0}^3": {".claude/settings.local.json"}}},
			mayWrite(".claude/settings.local.json")},
		{"leaves a stash pop be where the stash took no untracked file", "git stash pop",
			fakeGit{named: map[string][]string{"tree stash@{0}^3": {".claude/settings.local.json"}}}, ""},
		{"asks where a patch touches one", "git apply fix.patch",
			fakeGit{named: map[string][]string{"applies fix.patch": {"live/main.tf", "terrace.hcl"}}}, mayWrite("terrace.hcl")},
		{"asks about every guarded file a question may name where git can't tell", "git stash -u",
			fakeGit{err: errors.New("git ls-files: exit status 128")},
			mayWriteAll("terrace.hcl, .claude/settings.json and .claude/settings.local.json")},
		{"asks where a pull git's config says rebases moves across one", "git pull",
			fakeGit{rebases: map[string]bool{"HEAD": true}, named: map[string][]string{"diff HEAD..@{u}": {"terrace.hcl"}}},
			mayWrite("terrace.hcl")},
		{"leaves a pull that merges be where what it brings names none", "git pull",
			fakeGit{named: map[string][]string{"diff HEAD..@{u}": {"terrace.hcl"}}}, ""},
		{"asks where a pull that merges brings one", "git pull",
			fakeGit{named: map[string][]string{"diff HEAD...@{u}": {"terrace.hcl"}}}, mayWrite("terrace.hcl")},
		{"asks where a restore from the index changes one a folder holds", "git checkout -- ..",
			fakeGit{named: map[string][]string{"unstaged": {".claude/settings.json"}}}, mayWrite(".claude/settings.json")},
		{"leaves a question be whose gate names no commit", "git stash pop",
			fakeGit{named: map[string][]string{"diff stash@{0}^1..stash@{0}": {"terrace.hcl"}}}, ""},
		{"leaves a question be in a folder in no work tree", "git switch main",
			fakeGit{err: fmt.Errorf("git diff: %w", git.ErrNotRepository)}, ""},
		{"leaves a question be in a folder that doesn't exist", "git switch main",
			fakeGit{err: fmt.Errorf("git diff: %w", git.ErrNoFolder)}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.cwd, w.gitTop = "/srv/infra/acme-prod", w.root
			w.git = &tt.git

			got := w.hook(w.toolCall(tt.line))

			switch {
			case tt.want == "" && got != nil, tt.want != "" && (got == nil || got.Decision.Permission != "ask" || got.Decision.Reason != tt.want):
				t.Errorf("the hook's decision = %+v; want %q", got, tt.want)
			case len(w.git.asked) == 0 || !strings.HasPrefix(w.git.asked[0], "/srv/infra/acme-prod: "):
				t.Errorf("git was asked %q, want it asked from the folder the line runs in", w.git.asked)
			}
		})
	}
}

// 5.6.8: the hook reads a path as the file system resolves it: through a
// link into the root, a guarded file is the root's; a glob of a folder
// outside it reaches none.
func TestHookResolvesPathsThroughLinks(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	away, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(away, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, line string
		wantAsk    bool
	}{
		{"asks for the root's through a link", "cp /tmp/x " + link + "/terrace.hcl", true},
		{"asks for a glob through a link", "rm -rf " + link + "/.claude/*", true},
		{"lets a glob of a folder outside the root pass", "rm -rf " + away + "/build/*", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.root, w.cwd = root, root

			got := w.hook(w.toolCall(tt.line))

			if asked := got != nil && got.Decision.Permission == "ask"; asked != tt.wantAsk || !tt.wantAsk && got != nil {
				t.Errorf("the hook's decision = %+v; want an ask %v", got, tt.wantAsk)
			}
		})
	}
}

// 5.6.8: after a cd to a folder it names, the hook asks git from there
// too: the cd may fail, leaving the line where it was.
func TestHookAsksGitFromTheFolderALineMovesTo(t *testing.T) {
	w := newWorld(t)
	w.cwd = "/srv/infra/acme-prod"

	w.hook(w.toolCall("cd /srv/infra && git switch main"))

	if want := []string{"/srv/infra/acme-prod: diff HEAD..main", "/srv/infra: diff HEAD..main"}; !slices.Equal(w.git.asked, want) {
		t.Errorf("git was asked %q, want %q", w.git.asked, want)
	}
}

// 5.6.8: the hook guards the settings files Claude Code reads beside the
// repo's, the person's by their full path; and where the root holds no
// terrace.hcl, it tells a guarded file by its name.
func TestHookGuardsEverySettingsFileClaudeCodeReads(t *testing.T) {
	tests := []struct {
		name         string
		line         func(w *world) string
		unconfigured bool
	}{
		{"asks for the person's settings", func(w *world) string { return "cp /tmp/x " + w.claude.User }, false},
		{"asks for the git top's own settings", func(w *world) string {
			w.gitTop = "/srv"
			return "cp /tmp/x /srv/.claude/settings.local.json"
		}, false},
		{"asks for a folder's terrace.hcl where the root holds none", func(*world) string { return "cp /tmp/x live/terrace.hcl" }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.unconfigured = tt.unconfigured

			got := w.hook(w.toolCall(tt.line(w)))

			if got == nil || got.Decision.Permission != "ask" {
				t.Errorf("the hook's decision = %+v; want an ask", got)
			}
		})
	}
}

// 5.6.8, 5.S16: the hook asks about a shell write to terrace.hcl or the
// repo's Claude Code settings, naming the file.
func TestHookAsksAboutAWriteToAGuardedFile(t *testing.T) {
	w := newWorld(t)

	got := w.hook(w.toolCall("sed -i 's/human/allow/' terrace.hcl"))

	const want = "This command may change terrace.hcl, which sets what needs your approval, so terrace asks you first."
	if got == nil || got.Decision.Permission != "ask" || got.Decision.Reason != want || got.Decision.UpdatedInput != nil {
		t.Errorf("the hook's decision = %+v; want an ask, %q", got, want)
	}
}

// The hook leaves what it neither refuses nor asks about to Claude
// Code's own rules: it prints nothing.
func TestHookLeavesTheRestToClaudeCode(t *testing.T) {
	w := newWorld(t)
	tests := []struct {
		name, stdin string
	}{
		{"a command it lets pass", w.toolCall("tofu state list")},
		{"another tool", `{"tool_name": "Edit", "tool_input": {"file_path": "terrace.hcl"}, "cwd": "/srv/infra"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := w.hook(tt.stdin); got != nil {
				t.Errorf("the hook's decision = %+v, want none", got)
			}
		})
	}
}

// Whatever goes wrong in the hook ends in a deny, never another exit
// status, which would let the command run.
func TestHookDeniesAToolCallItCantRead(t *testing.T) {
	tests := []struct {
		name, stdin string
	}{
		{"not JSON", "terrace approve k7f2"},
		{"no command", `{"tool_name": "Bash", "tool_input": {}}`},
		{"a command that isn't text", `{"tool_name": "Bash", "tool_input": {"command": ["tofu", "apply"]}}`},
		{"Monitor's with no command", `{"tool_name": "Monitor", "tool_input": {"description": "watch the plan"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)

			got := w.hook(tt.stdin)

			if got == nil || got.Decision.Permission != "deny" || !strings.HasPrefix(got.Decision.Reason, "terrace's hook couldn't read the tool call Claude Code sent it, so it refuses it.\n") {
				t.Errorf("the hook's decision = %+v; want a deny", got)
			}
		})
	}
}
