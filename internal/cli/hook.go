package cli

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/hook"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// statusBlocked is the exit status that has Claude Code block the tool
// call, with the hook's stderr as the reason. Any other failing status
// lets the call run.
const statusBlocked = 2

// hookCommand is Claude Code's PreToolUse hook (5.6): it reads the tool
// call Claude Code sends on stdin and writes one decision on stdout, or
// none, which leaves the call to Claude Code's own rules. It exits 0, or
// 2 where it can't write its decision; whatever else goes wrong in it ends
// in a deny, since any other status would let the call run.
func (c commands) hookCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "Claude Code's PreToolUse hook: Claude Code runs it, people don't",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := c.decide(cmd.Context(), cmd.InOrStdin())
			if d == nil {
				return nil
			}
			if err := writeJSON(cmd.OutOrStdout(), hookOutput{Decision: *d}); err != nil {
				// A failed write to stderr has nowhere left to go.
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "terrace's hook couldn't give its decision, so it blocks the command: %v\n", err)
				return exit(statusBlocked)
			}
			return nil
		},
	}
}

// hookInput is what the hook reads of the tool call Claude Code sends.
type hookInput struct {
	ToolName  string         `json:"tool_name"`
	ToolInput jsontext.Value `json:"tool_input"`
	// Cwd is the session's folder, which a run's code is looked up from.
	Cwd string `json:"cwd"`
}

// shellInput is what the hook reads of the input of a tool that runs a
// shell command, Bash's or Monitor's: its command, or Monitor's
// WebSocket, which runs none.
type shellInput struct {
	Command *string        `json:"command"`
	WS      jsontext.Value `json:"ws"`
}

// hookOutput is the hook's decision, as Claude Code reads it.
type hookOutput struct {
	Decision hookDecision `json:"hookSpecificOutput"`
}

// hookDecision is a deny, whose reason the model sees, or an ask, whose
// reason the person sees in the prompt, with the tool's input the prompt
// shows and runs on a Yes, where it's changed.
type hookDecision struct {
	Event        string         `json:"hookEventName"`
	Permission   string         `json:"permissionDecision"`
	Reason       string         `json:"permissionDecisionReason"`
	UpdatedInput jsontext.Value `json:"updatedInput,omitzero"`
}

func deny(reason string) *hookDecision {
	return &hookDecision{Event: "PreToolUse", Permission: "deny", Reason: reason}
}

func ask(reason string, input jsontext.Value) *hookDecision {
	return &hookDecision{Event: "PreToolUse", Permission: "ask", Reason: reason, UpdatedInput: input}
}

// decide is the hook's decision on the tool call stdin holds: a deny for
// what the hook refuses (5.6.2–5.6.5, 5.6.10), an ask for a write to a
// guarded file (5.6.8) or for `terrace approve <code>` alone (5.6.6), and
// none for the rest.
func (c commands) decide(ctx context.Context, stdin io.Reader) *hookDecision {
	in, command, err := readHookInput(stdin)
	switch {
	case err != nil:
		return deny("terrace's hook couldn't read the tool call Claude Code sent it, so it refuses it: " + err.Error())
	case command == nil:
		return nil
	}
	at := c.place(ctx, in.Cwd)
	v := hook.Read(*command, at)
	if len(v.Refusals) > 0 {
		return deny(refusals(v.Refusals))
	}
	written := c.gitWrites(ctx, v)
	switch {
	case len(written) > 0:
		return ask(writes(written), nil)
	case v.Approve != "":
		return c.askApproval(ctx, in, v.Approve)
	}
	return nil
}

// readHookInput reads the tool call on stdin, and its command line where
// it's a tool the hook is matched on that runs one: nil for another tool,
// and for Monitor's WebSocket.
func readHookInput(stdin io.Reader) (hookInput, *string, error) {
	var in hookInput
	b, err := io.ReadAll(stdin)
	if err != nil {
		return in, nil, err
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return in, nil, err
	}
	if !claudecode.Hooked(in.ToolName) {
		return in, nil, nil
	}
	var shell shellInput
	if err := json.Unmarshal(in.ToolInput, &shell); err != nil {
		return in, nil, err
	}
	switch {
	case shell.Command != nil:
		return in, shell.Command, nil
	case in.ToolName == "Monitor" && len(shell.WS) > 0:
		return in, nil, nil
	}
	return in, nil, errors.New("its tool_input holds no command")
}

// place is where the command runs, from the folder cwd, or the command's
// own where Claude Code names none: its repo's root, where it holds a
// terrace.hcl, and the settings files Claude Code reads there. What can't
// be found is left out, which leaves the hook telling a guarded file by
// its name alone.
func (c commands) place(ctx context.Context, cwd string) hook.Place {
	cwd, err := c.cwd(cwd)
	if err != nil {
		return hook.Place{}
	}
	r, err := c.deps.Records.Locate(ctx, cwd)
	if err != nil {
		return hook.Place{}
	}
	at := hook.Place{Cwd: r.Cwd, Top: r.GitTop, Home: c.deps.Home, Resolve: resolver{}.resolved}
	if r.Configured {
		at.Root = r.Root
	}
	where := c.claudeWhere(r)
	at.Settings = where.Files()
	return at
}

// resolver resolves paths as the file system does, each folder once: a
// line may name thousands of files in a handful of folders.
type resolver map[string]resolution

// resolution is a path as the file system resolves it, and whether it
// exists.
type resolution struct {
	path   string
	exists bool
}

// resolved is p, an absolute path, as the file system resolves it: the
// links of its longest prefix that exists followed, the rest as written.
func (r resolver) resolved(p string) string { return r.resolve(filepath.Clean(p)).path }

func (r resolver) resolve(p string) resolution {
	if got, ok := r[p]; ok {
		return got
	}
	var got resolution
	if parent := filepath.Dir(p); parent == p {
		got = resolution{path: p, exists: true}
	} else {
		above := r.resolve(parent)
		got = resolution{path: filepath.Join(above.path, filepath.Base(p))}
		if above.exists {
			got = followed(got.path)
		}
	}
	r[p] = got
	return got
}

// followed is p, whose folder is resolved, with p followed where it's a
// link, and whether it exists.
func followed(p string) resolution {
	info, err := os.Lstat(p)
	switch {
	case err != nil:
		return resolution{path: p}
	case info.Mode()&fs.ModeSymlink == 0:
		return resolution{path: p, exists: true}
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return resolution{path: real, exists: true}
	}
	return resolution{path: p}
}

// gitWrites are the guarded files v's line writes: those it names, and
// those git names in answer to its questions; where git can't answer, the
// files a question says the line may write.
func (c commands) gitWrites(ctx context.Context, v hook.Verdict) []string {
	written := v.Writes
	for _, q := range v.Git {
		named, err := c.answer(ctx, q)
		if err != nil {
			named = q.Files
		}
		for _, f := range named {
			if !slices.Contains(written, f) {
				written = append(written, f)
			}
		}
	}
	return written
}

// answer is the guarded files git names in answer to q: none where q's
// gate names no commit, or its folder is in no work tree, or doesn't
// exist, where the command fails, writing nothing.
func (c commands) answer(ctx context.Context, q hook.GitQuestion) ([]string, error) {
	named, err := c.gated(ctx, q)
	if errors.Is(err, git.ErrNotRepository) || errors.Is(err, git.ErrNoFolder) {
		return nil, nil
	}
	return named, err
}

// gated is the guarded files git names in answer to q, where its gate is a
// commit.
func (c commands) gated(ctx context.Context, q hook.GitQuestion) ([]string, error) {
	if q.Gate != "" {
		if commit, err := c.deps.Git.IsCommit(ctx, q.Dir, q.Gate); err != nil || !commit {
			return nil, err
		}
	}
	return c.asked(ctx, q)
}

// asked is the guarded files git names in answer to q.
func (c commands) asked(ctx context.Context, q hook.GitQuestion) ([]string, error) {
	g := c.deps.Git
	switch q.Kind {
	case hook.GitDiffers:
		return g.Differs(ctx, q.Dir, q.Rev, q.Specs)
	case hook.GitChanged:
		return g.Changed(ctx, q.Dir, q.Rev, q.Specs)
	case hook.GitUnstaged:
		return g.Unstaged(ctx, q.Dir, q.Specs)
	case hook.GitUntracked:
		return g.Untracked(ctx, q.Dir, q.Specs)
	case hook.GitOthers:
		return g.Others(ctx, q.Dir, q.Specs)
	case hook.GitTree:
		return g.Tree(ctx, q.Dir, q.Rev, q.Specs)
	case hook.GitCheckout:
		return c.checkedOut(ctx, q)
	case hook.GitApplies:
		paths, err := g.Applies(ctx, q.Dir, q.Rev)
		return slices.DeleteFunc(paths, func(p string) bool { return !hook.Guarded(p) }), err
	case hook.GitPull:
		rebases, err := g.Rebases(ctx, q.Dir, q.From)
		if err != nil {
			return nil, err
		}
		if rebases {
			return g.Differs(ctx, q.Dir, q.Move(), q.Specs)
		}
		return g.Differs(ctx, q.Dir, q.Merge(), q.Specs)
	}
	return q.Files, nil
}

// checkedOut is what git checkout's lone operand writes, as git tells it:
// the move to it where it's a commit; nothing where it's a path git
// tracks; and where it's neither, the files q says the line may write,
// as git may make a branch of a remote's of that name.
func (c commands) checkedOut(ctx context.Context, q hook.GitQuestion) ([]string, error) {
	g := c.deps.Git
	commit, err := g.IsCommit(ctx, q.Dir, q.Rev)
	switch {
	case err != nil:
		return nil, err
	case commit:
		return g.Differs(ctx, q.Dir, q.Move(), q.Specs)
	}
	tracked, err := g.Tracks(ctx, q.Dir, q.Rev)
	if err != nil || tracked {
		return nil, err
	}
	return q.Files, nil
}

// cwd is the folder Claude Code names, or the command's own where it
// names none.
func (c commands) cwd(named string) (string, error) {
	if named != "" {
		return named, nil
	}
	wd, err := c.deps.Getwd()
	if err != nil {
		return "", fmt.Errorf("read the current folder: %w", err)
	}
	return wd, nil
}

// askApproval is the hook's decision on `terrace approve <code>` alone:
// an ask, with the run's one-line summary as its reason, on the command
// pinned to the question the run asks now (5.4.7, 5.6.6); a deny, in
// approve's own words, for a run with nothing to approve (5.6.7), or one
// that can't be read.
func (c commands) askApproval(ctx context.Context, in hookInput, code seam.Code) *hookDecision {
	zone := c.deps.Now().Location()
	st, err := c.runState(ctx, in.Cwd, code)
	if err != nil {
		return deny(message(err, zone))
	}
	if !st.AwaitsApproval() {
		return deny(message(&record.NotWaitingError{Run: st}, zone))
	}
	input, err := withCommand(in.ToolInput, approveLine(code, st.Question))
	if err != nil {
		return deny("terrace's hook couldn't pin the question to approve, so it refuses it: " + err.Error())
	}
	return ask(oneLine(st), input)
}

// runState is the run code names, as it stands, in the repo of the folder
// cwd, or the folder the command runs in where Claude Code names none.
func (c commands) runState(ctx context.Context, cwd string, code seam.Code) (record.RunState, error) {
	cwd, err := c.cwd(cwd)
	if err != nil {
		return record.RunState{}, err
	}
	r, err := c.deps.Records.Open(ctx, cwd)
	if err != nil {
		return record.RunState{}, err
	}
	run, err := r.Store.Run(code)
	if err != nil {
		return record.RunState{}, err
	}
	st, err := runs.State(ctx, run)
	if err == nil {
		err = st.Unreadable
	}
	return st, err
}

// withCommand is the tool's input with its command line command, every
// other field kept: Claude Code replaces the input whole.
func withCommand(input jsontext.Value, command string) (jsontext.Value, error) {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, err
	}
	v, err := json.Marshal(command)
	if err != nil {
		return nil, err
	}
	fields["command"] = v
	return json.Marshal(fields, json.Deterministic(true))
}

// oneLine is the run's one-line summary, the reason Claude Code's prompt
// shows for its approve (5.3.4, 7.7.4): its code, verb, target from the
// repo's root and tier, its counts, and what the approval leads to.
func oneLine(st record.RunState) string {
	line := fmt.Sprintf("terrace %s: %s %s (tier %s)", st.Code, st.Verb, st.Target, st.Tier)
	if st.Summary != nil {
		line += " · " + counts(st.Summary.Totals())
	}
	return line + " · " + leadsTo(st)
}

// counts are totals as marks, zero counts left out.
func counts(t seam.Totals) string {
	var parts []string
	for _, c := range []struct {
		mark string
		n    int
	}{{"+", t.Add}, {"~", t.Change}, {"±", t.Replace}, {"-", t.Destroy}, {"←", t.Import}, {"→", t.Move}, {"⊖", t.Forget}} {
		if c.n > 0 {
			parts = append(parts, fmt.Sprintf("%s%d", c.mark, c.n))
		}
	}
	if len(parts) == 0 {
		return "no changes"
	}
	return strings.Join(parts, " ")
}

// leadsTo is what the run's approval leads to.
func leadsTo(st record.RunState) string {
	switch {
	case st.Needs == seam.NeedClickAndSignin:
		return "then the delete sign-in"
	case st.State == seam.StatePlanned:
		return "then the apply of this plan"
	case st.Verb == config.VerbDestroy:
		return "then the destroy"
	}
	return "then the apply"
}

// refusals words what the hook refuses, a sentence each, each saying what
// to run instead (5.6.9).
func refusals(rs []hook.Refusal) string {
	words := make([]string, len(rs))
	for i, f := range rs {
		words[i] = refusal(f)
	}
	return strings.Join(words, " ")
}

func refusal(f hook.Refusal) string {
	switch f := f.(type) {
	case hook.ToolCommand:
		return toolRefused(f)
	case hook.ApproveForm:
		code := "<code>"
		if f.Code != "" {
			code = string(f.Code)
		}
		return fmt.Sprintf("terrace refuses terrace approve in this form, which Claude Code's ask rule doesn't match: run `terrace approve %s` alone, as the whole command line.", code)
	case hook.Unreadable:
		return fmt.Sprintf("terrace's hook can't read this command line, so it refuses it: %s. Write it as plain commands, with the tool's words literal.", unreadableWhy(f))
	}
	return fmt.Sprintf("terrace's hook refuses this command line: %v.", f)
}

// toolRefused words a raw tool command refused, and the way terrace
// takes instead.
func toolRefused(f hook.ToolCommand) string {
	raw := fmt.Sprintf("terrace refuses raw `%s %s`", f.Tool, f.Command)
	switch f.Command {
	case "apply":
		return raw + ": run `terrace apply <target> --json`, which plans, asks the user where the tier needs it, and applies."
	case "destroy", "apply -destroy":
		return raw + ": run `terrace destroy <target> --json`, which plans the destroy, asks the user where the tier needs it, and destroys."
	case "import", "state mv", "state rm":
		return raw + ": imports, moves and removals go through OpenTofu's import, moved and removed blocks, applied with `terrace apply <target> --json`."
	case "refresh":
		return raw + ", which writes state: `terrace plan <target> --json` shows the drift, and `terrace apply <target> --json` takes it in."
	case "test":
		return raw + ", which applies real resources: ask the user to run it in their own terminal."
	}
	return raw + ", which writes state: ask the user to run it in their own terminal."
}

// unreadableWhy words why the hook can't read a command.
func unreadableWhy(f hook.Unreadable) string {
	switch f.Reason {
	case hook.ReasonParse:
		return "it doesn't parse as a shell's: " + f.Detail
	case hook.ReasonComputedCommand:
		return "a command's name is computed, so what it runs can't be told"
	case hook.ReasonComputedScript:
		return fmt.Sprintf("the script %s runs is computed", f.Command)
	case hook.ReasonPipedScript:
		return fmt.Sprintf("%s reads its script from a pipe", f.Command)
	case hook.ReasonComputedWords:
		return fmt.Sprintf("%s's words are computed or globbed, so what it runs can't be told", f.Command)
	case hook.ReasonXargs:
		return fmt.Sprintf("%s takes words from xargs or parallel, so what it runs can't be told", f.Command)
	case hook.ReasonGlobQualifier:
		return fmt.Sprintf("the word %s holds an extended glob, which zsh reads as a glob qualifier that may run a command", f.Command)
	case hook.ReasonNested:
		return "it nests scripts within scripts deeper than the hook reads"
	}
	return string(f.Reason)
}

// writes words a command line's writes to guarded files, which the person
// approves (5.6.8).
func writes(names []string) string {
	return fmt.Sprintf("This command may write %s, which guards terrace's approval gate: terrace asks you first.", strings.Join(names, " and "))
}
