package cli_test

import (
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// 5.3.4, 5.6.6, 5.S7, 5.S21: for `terrace approve <code>` alone, the hook
// asks, with the run's one-line summary as the reason the person sees,
// and pins the question the run asks on the command the prompt runs,
// keeping the tool's other fields.
func TestHookAsksAboutAnApproveWithTheRunsOneLineSummary(t *testing.T) {
	tests := []struct {
		name       string
		arrange    func(w *world)
		wantReason string
	}{
		{"an apply waiting for the click", func(w *world) { w.waiting(seam.NeedClick) },
			"terrace k7f2: apply acme-prod/production (tier production) · ~4 · then the apply"},
		{"an apply waiting for the click and the sign-in", func(w *world) { w.waiting(seam.NeedClickAndSignin) },
			"terrace k7f2: apply acme-prod/production (tier production) · ~4 · then the delete sign-in"},
		{"a plan whose offer stands", func(w *world) { w.planned(seam.NeedClick) },
			"terrace k7f2: plan acme-prod/production (tier production) · +1 ~1 · then the apply of this plan"},
		{"a destroy waiting", func(w *world) {
			run := w.start(started("destroy"))
			w.append(run,
				seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick,
					Units: []seam.UnitChanges{{Unit: vpc, Changes: []seam.Change{{Kind: seam.ChangeKindDestroy, Address: "aws_vpc.main"}}}}},
				seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)})
		}, "terrace k7f2: destroy acme-prod/production (tier production) · -1 · then the destroy"},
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

	const want = "terrace k7f2: apply acme-prod/production (tier production) · ~4 · then the apply"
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

	if want := "approved; k7f2 is applying: terrace watch k7f2\n"; code != 0 || stdout != want {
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
		}, wantReason: "run k7f2 has already ended: expired at 15:00"},
		{name: "a run that's applying", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClick)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, wantReason: "run k7f2 isn't waiting: it's applying"},
		{name: "a run whose click is held for a login", arrange: func(t *testing.T, w *world) {
			heldFor(t, w, "acme-prod-apply")
		}, wantReason: "run k7f2 isn't waiting for approval: its click has landed, and it waits for profile acme-prod-apply to sign in"},
		{name: "a run waiting for the sign-in", arrange: func(t *testing.T, w *world) {
			run := w.waiting(seam.NeedClickAndSignin)
			if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, wantReason: "run k7f2 isn't waiting: it's waiting for the delete sign-in"},
		{name: "no run", arrange: func(*testing.T, *world) {}, wantReason: `no kept run has code "k7f2"`},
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

// 5.6.2–5.6.5, 5.6.9, 5.6.10, 5.S14, 5.S15: the hook refuses a raw
// tool's write, approve in any other form, and a line it can't read, and
// says what to run instead.
func TestHookRefusesSayingWhatToRunInstead(t *testing.T) {
	tests := []struct {
		name, command, wantReason string
	}{
		{"approve under sh -c", `sh -c "terrace approve k7f2"`,
			"terrace refuses terrace approve in this form, which Claude Code's ask rule doesn't match: run `terrace approve k7f2` alone, as the whole command line."},
		{"approve by full path", "/opt/homebrew/bin/terrace approve k7f2",
			"terrace refuses terrace approve in this form, which Claude Code's ask rule doesn't match: run `terrace approve k7f2` alone, as the whole command line."},
		{"approve under mise exec", "mise exec -- terrace approve k7f2",
			"terrace refuses terrace approve in this form, which Claude Code's ask rule doesn't match: run `terrace approve k7f2` alone, as the whole command line."},
		{"approve naming no code", "terrace approve",
			"terrace refuses terrace approve in this form, which Claude Code's ask rule doesn't match: run `terrace approve <code>` alone, as the whole command line."},
		{"terragrunt's apply", "terragrunt run --all apply",
			"terrace refuses raw `terragrunt apply`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."},
		{"a destroy", "tofu apply -destroy",
			"terrace refuses raw `tofu apply -destroy`: run `terrace destroy <target> --json`, which plans the destroy, asks the user where the tier needs it, and destroys."},
		{"a state removal", "tofu state rm aws_s3_bucket.logs",
			"terrace refuses raw `tofu state rm`: imports, moves and removals go through OpenTofu's import, moved and removed blocks, applied with `terrace apply <target> --json`."},
		{"a state write of the user's", "terraform force-unlock 1234",
			"terrace refuses raw `terraform force-unlock`, which writes state: ask the user to run it in their own terminal."},
		{"two refusals", "tofu apply; tofu taint aws_instance.web",
			"terrace refuses raw `tofu apply`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies. " +
				"terrace refuses raw `tofu taint`, which writes state: ask the user to run it in their own terminal."},
		{"a script piped to a shell", "echo 'tofu apply' | sh",
			"terrace's hook can't read this command line, so it refuses it: sh reads its script from a pipe. Write it as plain commands, with the tool's words literal."},
		{"a line that doesn't parse", "echo 'unterminated",
			"terrace's hook can't read this command line, so it refuses it: it doesn't parse as a shell's: 1:6: reached EOF without closing quote `'`. Write it as plain commands, with the tool's words literal."},
		{"a refresh", "tofu refresh",
			"terrace refuses raw `tofu refresh`, which writes state: `terrace plan <target> --json` shows the drift, and `terrace apply <target> --json` takes it in."},
		{"a test", "tofu test",
			"terrace refuses raw `tofu test`, which applies real resources: ask the user to run it in their own terminal."},
		{"a workspace delete", "tofu workspace delete acme-staging",
			"terrace refuses raw `tofu workspace delete`, which writes state: ask the user to run it in their own terminal."},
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

	const want = "terrace refuses raw `tofu apply`: run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."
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
		{"lets a copy out of the repo pass", "/srv/infra", "cp terrace.hcl /tmp/terrace.hcl", false},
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

// 5.6.8, 5.S16: the hook asks about a shell write to terrace.hcl or the
// repo's Claude Code settings, naming the file.
func TestHookAsksAboutAWriteToAGuardedFile(t *testing.T) {
	w := newWorld(t)

	got := w.hook(w.toolCall("sed -i 's/human/allow/' terrace.hcl"))

	const want = "This command may write terrace.hcl, which guards terrace's approval gate: terrace asks you first."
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

			if got == nil || got.Decision.Permission != "deny" || !strings.HasPrefix(got.Decision.Reason, "terrace's hook couldn't read the tool call Claude Code sent it, so it refuses it: ") {
				t.Errorf("the hook's decision = %+v; want a deny", got)
			}
		})
	}
}
