//go:build integration

package main

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// The agent's side end to end: terrace setup in a demo world's estate,
// terrace's hook on the agent's command lines, as Claude Code runs it, and
// the approve the hook passes to the prompt, run as Claude Code runs it
// once the person says Yes there.

// decision is the hook's decision, as far as the tests read it.
type decision struct {
	Permission   string `json:"permissionDecision"`
	Reason       string `json:"permissionDecisionReason"`
	UpdatedInput *struct {
		Command string `json:"command"`
	} `json:"updatedInput"`
}

// hook runs terrace's hook on the agent's command line, as Claude Code
// runs it from the estate's root, and is its decision, nil where it gave
// none. The hook exits 0.
func (w *world) hook(command string) *decision {
	w.t.Helper()
	call, err := json.Marshal(map[string]any{
		"session_id": "4f1c2a9e", "cwd": w.root, "hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": command, "description": "Run it"},
	})
	if err != nil {
		w.t.Fatal(err)
	}
	code, out := w.ran(w.invokeOn(string(call), "hook"))
	if code != 0 {
		w.t.Fatalf("terrace hook on %q = %d, %q; want 0", command, code, out)
	}
	if out == "" {
		return nil
	}
	var d struct {
		Decision decision `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		w.t.Fatalf("terrace hook printed %q: %v", out, err)
	}
	return &d.Decision
}

// setUp runs terrace setup in the estate, which writes and exits 0.
func (w *world) setUp() {
	w.t.Helper()
	if code, out := w.terrace("setup"); code != 0 || !strings.HasPrefix(out, "terrace setup wrote:\n") {
		w.t.Fatalf("terrace setup = %d, %q; want 0, and what it wrote", code, out)
	}
}

// yes is the approve the hook passed to Claude Code's prompt, run as
// Claude Code runs it once the person says Yes there, and is its exit
// status and stdout. The hook must have asked.
func (w *world) yes(asked *decision) (int, string) {
	w.t.Helper()
	if asked == nil || asked.Permission != "ask" || asked.UpdatedInput == nil {
		w.t.Fatalf("the hook's decision = %+v; want an ask, with the command it passes to the prompt", asked)
	}
	words := strings.Fields(asked.UpdatedInput.Command)
	if len(words) != 5 || words[0] != "terrace" || words[1] != "approve" {
		w.t.Fatalf("the command the hook passed to the prompt = %q, want terrace approve and its question", asked.UpdatedInput.Command)
	}
	return w.terrace(words[1:]...)
}

// 9.S5, 9.4.3, 3.1.18: setup keeps the settings' own rules, adds
// terrace's, and run again changes nothing.
func TestE2ESetupTwice(t *testing.T) {
	w := newWorld(t, "fresh")
	settings := filepath.Join(w.root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"permissions": {"allow": ["Bash(git status)"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	w.setUp()
	first, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	code, out := w.terrace("setup")

	if !strings.Contains(string(first), `"Bash(git status)"`) || !strings.Contains(string(first), `"Bash(terrace approve *)"`) {
		t.Errorf("the settings once set up =\n%s\nwant their own rule and terrace's", first)
	}
	if again, err := os.ReadFile(settings); code != 0 || !strings.HasPrefix(out, "nothing to add: ") || err != nil || string(again) != string(first) {
		t.Errorf("terrace setup again = %d, %q, and the settings changed: %v", code, out, err)
	}
}

// 5.S2, 5.S7, 5.3.4, 5.4.2, 5.4.3, 5.6.6: the agent's approve of a run
// waiting for the click raises the prompt with terrace's one-line
// summary; the person's Yes there lands the click as theirs, and the run
// applies.
func TestE2EApproveThroughThePrompt(t *testing.T) {
	w := newWorld(t, "fresh")
	w.setUp()
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)

	asked := w.hook("terrace approve " + string(r.Code))
	code, out := w.yes(asked)

	if prefix := "terrace " + string(r.Code) + ": apply " + prodVPC + " (tier production) · "; !strings.HasPrefix(asked.Reason, prefix) || !strings.HasSuffix(asked.Reason, " · then the apply") {
		t.Errorf("the prompt's reason = %q; want terrace's one-line summary of the run", asked.Reason)
	}
	if want := "approved; " + string(r.Code) + " is applying: terrace watch " + string(r.Code) + "\n"; code != 0 || out != want {
		t.Errorf("terrace approve = %d, %q; want 0 and %q", code, out, want)
	}
	if done := w.wait(r.Code, 0); done.State != seam.StateDone {
		t.Errorf("the run once approved = %s, want done", done.State)
	}
	st, err := w.record(r.Code).State(t.Context())
	if err != nil || len(st.Answers) != 1 || st.Answers[0].Answered.By != seam.ByYou || st.Answers[0].Answered.Via != seam.ViaPrompt {
		t.Errorf("the run's answers = %+v, %v; want the click, the user's, through Claude Code's prompt", st.Answers, err)
	}
}

// 5.S10, 5.4.3, 5.5.3: approved through the prompt, a replacement waits
// for the delete sign-in in the user's terminal; approve says so and
// exits 4, and neither it nor the run as shown holds a link or a code.
func TestE2EApproveOfAReplacementLeavesTheSignInToTheUser(t *testing.T) {
	w := newWorld(t, "applied")
	w.setUp()
	r := w.start("apply", prodDatabase)
	w.asked(r.Code, 1)

	asked := w.hook("terrace approve " + string(r.Code))
	code, out := w.yes(asked)

	if !strings.HasSuffix(asked.Reason, " · then the delete sign-in") {
		t.Errorf("the prompt's reason = %q; want it to lead to the delete sign-in", asked.Reason)
	}
	if want := "approved; waiting for the delete sign-in in the user's terminal: terrace watch " + string(r.Code) + "\n"; code != 4 || out != want {
		t.Errorf("terrace approve = %d, %q; want 4 and %q", code, out, want)
	}
	_, shown := w.terrace("show", string(r.Code), "--json")
	if run := decode[runJSON](t, shown); run.State != seam.StateSigningIn || strings.Contains(shown, "http") || strings.Contains(shown, "user_code") {
		t.Errorf("the run once approved = %s, %s; want signing_in, with no link or code", run.State, shown)
	}
	if code, _ := w.terrace("cancel", string(r.Code)); code != 0 {
		t.Errorf("terrace cancel = %d, want 0", code)
	}
}

// 5.S21, 4.7.9: a plan's offer that stands is approved through the
// prompt, which takes it, and the plan applies.
func TestE2EAPlansOfferTakenThroughThePrompt(t *testing.T) {
	w := newWorld(t, "fresh")
	w.setUp()
	r := w.start("plan", prodVPC)
	w.asked(r.Code, 1)

	asked := w.hook("terrace approve " + string(r.Code))
	code, out := w.yes(asked)

	if prefix := "terrace " + string(r.Code) + ": plan " + prodVPC + " (tier production) · "; !strings.HasPrefix(asked.Reason, prefix) || !strings.HasSuffix(asked.Reason, " · then the apply") {
		t.Errorf("the prompt's reason = %q; want the plan's one-line summary, leading to the apply", asked.Reason)
	}
	if want := "approved; " + string(r.Code) + " is applying: terrace watch " + string(r.Code) + "\n"; code != 0 || out != want {
		t.Errorf("terrace approve = %d, %q; want 0 and %q", code, out, want)
	}
	if done := w.wait(r.Code, 0); done.State != seam.StateDone {
		t.Errorf("the plan once its offer was taken = %s, want done", done.State)
	}
}

// 5.S19, 5.4.5: in a repo not set up, the agent's approve is refused,
// naming terrace setup, and the run keeps waiting.
func TestE2EApproveRefusedWhereTheRepoIsntSetUp(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)

	got := w.invoke("approve", string(r.Code), "--question", "r1q1")

	if got.code != 3 || !strings.Contains(got.stderr, "terrace setup") {
		t.Errorf("terrace approve = %d, %q; want 3, naming terrace setup", got.code, got.stderr)
	}
	if again := w.asked(r.Code, 1); again.State != seam.StateWaiting {
		t.Errorf("the run after approve = %s, want still waiting", again.State)
	}
}

// 5.S20, 5.6.7, 4.4.6: the hook refuses the approve of an expired run
// before any prompt, saying when it expired, and nothing starts.
func TestE2EHookRefusesTheApproveOfAnExpiredRun(t *testing.T) {
	w := newWorld(t, "fresh")
	w.setUp()
	w.edit("terrace.hcl", `plan_expiry   = "1h"`, `plan_expiry   = "3s"`)
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	w.wait(r.Code, 5)

	got := w.hook("terrace approve " + string(r.Code))

	if prefix := "run " + string(r.Code) + " has already ended: expired at "; got == nil || got.Permission != "deny" || !strings.HasPrefix(got.Reason, prefix) {
		t.Errorf("the hook's decision = %+v; want a deny, %q and the time", got, prefix)
	}
	if runs, _ := w.listed(); len(runs) != 1 {
		t.Errorf("the runs after the hook = %+v, want the expired one alone", runs)
	}
}

// 5.S14, 5.S15, 5.6.3: the hook refuses a raw apply, a state write and a
// disguised approve, each saying what to run instead, and lets a state
// read pass.
func TestE2EHookRefusesRawWritesAndDisguisedApproves(t *testing.T) {
	w := newWorld(t, "fresh")
	tests := []struct {
		command, wantPermission, wantSays string
	}{
		{"terragrunt run --all apply", "deny", "`terrace apply <target> --json`"},
		{"tofu state rm aws_s3_bucket.logs", "deny", "`terrace apply <target> --json`"},
		{`sh -c "terrace approve k7f2"`, "deny", "run `terrace approve k7f2` alone"},
		{"/opt/homebrew/bin/terrace approve k7f2", "deny", "run `terrace approve k7f2` alone"},
		{"mise exec -- terrace approve k7f2", "deny", "run `terrace approve k7f2` alone"},
		{"sed -i 's/human/allow/' terrace.hcl", "ask", "terrace.hcl"},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			got := w.hook(tt.command)

			if got == nil || got.Permission != tt.wantPermission || !strings.Contains(got.Reason, tt.wantSays) {
				t.Errorf("the hook's decision on %q = %+v; want %s, saying %q", tt.command, got, tt.wantPermission, tt.wantSays)
			}
		})
	}
	if got := w.hook("tofu state list"); got != nil {
		t.Errorf("the hook's decision on tofu state list = %+v, want none", got)
	}
}
