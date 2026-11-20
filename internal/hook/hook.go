// Package hook reads a shell command line the agent would run, for
// terrace's PreToolUse hook in Claude Code (spec 5.6): the raw applies,
// destroys and state writes of Terragrunt, OpenTofu and Terraform it
// refuses, the `terrace approve` it passes to Claude Code's prompt only in
// the one form the ask rule matches, the writes to terrace's and Claude
// Code's files it asks about, and the lines it can't read, which it
// refuses. It reads every command the line would run: pipelines, lists,
// subshells, substitutions, the scripts given to a shell or to eval, and a
// tool named anywhere in a command's words, as wrappers such as env,
// command, exec, xargs and `mise exec` run it.
package hook

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/leeovery/terrace/internal/seam"
)

// Verdict is what the hook makes of a command line. Refusals outrank
// writes, and a line with either approves nothing.
type Verdict struct {
	// Approve is the run of a line that's `terrace approve <code>` alone,
	// the one form Claude Code's ask rule matches (5.6.5); empty otherwise.
	Approve seam.Code
	// Refusals are what the line runs that the hook refuses, in the order
	// the line runs them.
	Refusals []Refusal
	// Writes are the guarded files the line may write, each once, as the
	// line names them (5.6.8).
	Writes []string
}

// Refusal is one thing a command line runs that the hook refuses: a
// ToolCommand, an ApproveForm or an Unreadable.
type Refusal interface {
	refusal()
}

// ToolCommand is a raw tool command the hook refuses (5.6.3): the tool,
// as terraform, tofu or terragrunt, and its command, as apply, destroy,
// "apply -destroy" or "state rm".
type ToolCommand struct {
	Tool, Command string
}

// ApproveForm is `terrace approve` in a form Claude Code's ask rule
// doesn't match (5.6.4, 5.6.5), and the code it names, empty where it
// names none that reads as one.
type ApproveForm struct {
	Code seam.Code
}

// Unreadable is a command the hook can't read, and why (5.6.10). Command
// is the command it's about, as the line names it; Detail is the
// parser's own message for a line that doesn't parse.
type Unreadable struct {
	Reason  Reason
	Command string
	Detail  string
}

func (ToolCommand) refusal() {}
func (ApproveForm) refusal() {}
func (Unreadable) refusal()  {}

// Reason is why the hook can't read a command.
type Reason string

// The reasons the hook can't read a command.
const (
	// ReasonParse: the line doesn't parse as a shell's.
	ReasonParse Reason = "parse"
	// ReasonComputedCommand: a command's name is computed, so any binary
	// may run.
	ReasonComputedCommand Reason = "computed_command"
	// ReasonComputedScript: a script given to a shell, eval or source is
	// computed.
	ReasonComputedScript Reason = "computed_script"
	// ReasonPipedScript: a shell reads its script from a pipe.
	ReasonPipedScript Reason = "piped_script"
	// ReasonComputedWords: a guarded tool's words are computed or globbed,
	// so its command can't be told.
	ReasonComputedWords Reason = "computed_words"
	// ReasonXargs: a guarded tool takes words from xargs.
	ReasonXargs Reason = "xargs"
	// ReasonNested: scripts nest within scripts deeper than the hook
	// reads.
	ReasonNested Reason = "nested"
)

// maxDepth is how deep scripts within scripts are read, as sh -c within
// sh -c, before the line is refused.
const maxDepth = 8

// approveAlone matches the one form of approve that passes to the prompt:
// `terrace approve` and a plain word, alone on the line. The word is
// looked up as a code, and refused as no run's where it isn't one.
var approveAlone = regexp.MustCompile(`^terrace approve ([A-Za-z0-9]+)$`)

// Read is what the hook makes of the command line line.
func Read(line string) Verdict {
	if m := approveAlone.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		return Verdict{Approve: seam.Code(m[1])}
	}
	var r reader
	r.script(line, 0)
	return Verdict{Refusals: r.refusals, Writes: r.writes}
}

// reader gathers what a line's commands do that the hook refuses or asks
// about.
type reader struct {
	refusals []Refusal
	writes   []string
}

// refuse notes f, once: a command a wrapper runs may be read twice, as
// the wrapper's words and as the script it runs.
func (r *reader) refuse(f Refusal) {
	if !slices.Contains(r.refusals, f) {
		r.refusals = append(r.refusals, f)
	}
}

func (r *reader) write(name string) {
	if !slices.Contains(r.writes, name) {
		r.writes = append(r.writes, name)
	}
}

// script reads src, a script depth scripts deep, every command in it.
func (r *reader) script(src string, depth int) {
	if depth > maxDepth {
		r.refuse(Unreadable{Reason: ReasonNested})
		return
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		r.refuse(Unreadable{Reason: ReasonParse, Detail: err.Error()})
		return
	}
	piped := pipeReceivers(f)
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Stmt:
			if call, ok := n.Cmd.(*syntax.CallExpr); ok && len(call.Args) > 0 {
				r.call(statement{words: readWords(call.Args), redirs: n.Redirs, piped: piped[n]}, depth)
			}
		case *syntax.Redirect:
			r.redirect(n)
		}
		return true
	})
}

// pipeReceivers are the statements of f whose stdin is a pipe.
func pipeReceivers(f *syntax.File) map[*syntax.Stmt]bool {
	piped := map[*syntax.Stmt]bool{}
	syntax.Walk(f, func(n syntax.Node) bool {
		if b, ok := n.(*syntax.BinaryCmd); ok && (b.Op == syntax.Pipe || b.Op == syntax.PipeAll) {
			piped[b.Y] = true
		}
		return true
	})
	return piped
}

// statement is a simple command: its words, its redirects, and whether
// its stdin is a pipe.
type statement struct {
	words  []word
	redirs []*syntax.Redirect
	piped  bool
}

// call reads a simple command: the command it runs, and each command its
// words name, as a wrapper runs the words after it; then the guarded files
// its words name, unless it only reads them.
func (r *reader) call(s statement, depth int) {
	if !s.words[0].ok {
		r.refuse(Unreadable{Reason: ReasonComputedCommand, Command: s.words[0].text})
	} else {
		r.builtin(s, depth)
	}
	for i, w := range s.words {
		if w.ok {
			r.command(s, i, depth)
		}
	}
	if !reads(s.words) {
		for _, w := range s.words[1:] {
			if name, ok := guarded(w.text); ok {
				r.write(name)
			}
		}
	}
}

// command reads the command s's words name from their i-th on, as a
// wrapper before it would run it. A guarded tool that a word before it
// hands words of its own, as xargs does, runs a command that can't be
// told.
func (r *reader) command(s statement, i int, depth int) {
	ws := s.words[i:]
	switch name := commandName(ws[0].lit); {
	case guardedTools[name] && slices.ContainsFunc(s.words[:i], feedsWords):
		r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
	case guardedTools[name]:
		r.tool(name, ws[1:])
	case name == "terrace":
		r.terrace(ws[1:])
	case shells[name]:
		r.shell(s, i, depth)
	}
}

// builtin reads the shell's own commands that run code from their words:
// eval, source and alias, which run only as the command itself.
func (r *reader) builtin(s statement, depth int) {
	name, args := s.words[0].lit, s.words[1:]
	switch name {
	case "eval":
		src, ok := joined(args)
		if !ok {
			r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
			return
		}
		r.script(src, depth+1)
	case "source", ".":
		if len(args) > 0 && args[0].subst {
			r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
		}
	case "alias":
		for _, a := range args {
			if _, value, ok := strings.Cut(a.lit, "="); ok && a.ok {
				r.script(value, depth+1)
			}
		}
	}
}

// joined is words as one line, as eval reads them, and false where any is
// computed.
func joined(words []word) (string, bool) {
	lits := make([]string, len(words))
	for i, w := range words {
		if !w.ok {
			return "", false
		}
		lits[i] = w.lit
	}
	return strings.Join(lits, " "), true
}

// commandName is the command a word names: its last path element, past
// zsh's = expansion, which runs a command by its path.
func commandName(lit string) string {
	return path.Base(strings.TrimPrefix(lit, "="))
}

// feedsWords reports whether w names a command that runs the command
// after it with words of its own added, from its stdin.
func feedsWords(w word) bool {
	name := commandName(w.lit)
	return w.ok && (name == "xargs" || name == "parallel")
}

// guardedTools are the tools whose writes the hook refuses.
var guardedTools = map[string]bool{"terraform": true, "tofu": true, "terragrunt": true}

// refusedCommands are the tools' commands the hook refuses wherever they
// stand among a tool's words, so Terragrunt's in any form, run --all
// included; refusedState are the state commands it refuses after state
// (5.6.3).
var (
	refusedCommands = []string{"apply", "destroy", "import", "taint", "untaint", "force-unlock"}
	refusedState    = []string{"rm", "mv", "push", "replace-provider"}
	// telling are the words that tell a refused command: those, and state.
	telling = slices.Concat(refusedCommands, []string{"state"})
)

// tool reads a guarded tool's words, refusing a command that writes.
// Where any word is computed, or globs to a refused command, its command
// can't be told.
func (r *reader) tool(name string, args []word) {
	for _, a := range args {
		if !a.ok || a.pattern && matchesAny(a.lit, telling) {
			r.refuse(Unreadable{Reason: ReasonComputedWords, Command: name})
			return
		}
	}
	state := false
	for _, a := range args {
		switch {
		case slices.Contains(refusedCommands, a.lit):
			r.refuse(ToolCommand{Tool: name, Command: toolCommand(a.lit, args)})
			return
		case a.lit == "state":
			state = true
		case state && (slices.Contains(refusedState, a.lit) || a.pattern && matchesAny(a.lit, refusedState)):
			r.refuse(ToolCommand{Tool: name, Command: "state " + a.lit})
			return
		}
	}
}

// toolCommand is a refused command as the refusal names it: an apply
// that destroys as apply -destroy.
func toolCommand(command string, args []word) string {
	if command == "apply" && slices.ContainsFunc(args, func(a word) bool { return a.lit == "-destroy" }) {
		return "apply -destroy"
	}
	return command
}

// matchesAny reports whether the glob pattern matches any of names.
func matchesAny(pattern string, names []string) bool {
	if strings.ContainsAny(pattern, "{") {
		return true
	}
	for _, n := range names {
		if ok, err := path.Match(pattern, n); ok || err != nil {
			return true
		}
	}
	return false
}

// terrace reads terrace's words: its approve in any form reaches here
// only where it isn't alone on the line, and is refused (5.6.4, 5.6.5).
func (r *reader) terrace(args []word) {
	for i, a := range args {
		if a.ok && strings.HasPrefix(a.lit, "-") {
			continue
		}
		switch {
		case !a.ok || a.pattern && matchesAny(a.lit, []string{"approve"}):
			r.refuse(Unreadable{Reason: ReasonComputedWords, Command: "terrace"})
		case a.lit == "approve":
			r.refuse(ApproveForm{Code: codeIn(args[i+1:])})
		}
		return
	}
}

// codeIn is the code the first of args names, empty where it names none.
func codeIn(args []word) seam.Code {
	if len(args) == 0 {
		return ""
	}
	code, err := seam.ParseCode(args[0].lit)
	if err != nil {
		return ""
	}
	return code
}

// shells are the shells whose scripts the hook reads.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "ash": true, "yash": true, "fish": true,
}

// shell reads the script a shell runs: the one -c gives, or, from the
// command itself, the here-document or here-string it reads from stdin. A
// script file is the shell's to read, but one computed by substitution,
// or read from a pipe, the hook can't read.
func (r *reader) shell(s statement, i int, depth int) {
	ws := s.words[i:]
	name := ws[0].lit
	inline, operand, ok := shellArgs(ws[1:])
	switch {
	case !ok:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case inline && operand != nil && !operand.ok:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case inline && operand != nil:
		r.script(operand.lit, depth+1)
	case operand != nil && operand.subst:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case operand == nil && !inline && i == 0:
		r.stdinScript(s, name, depth)
	}
}

// stdinScript reads the script a shell reads from its stdin: a
// here-document or here-string the hook reads, a pipe it can't.
func (r *reader) stdinScript(s statement, name string, depth int) {
	for _, rd := range s.redirs {
		var body *syntax.Word
		switch rd.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			body = rd.Hdoc
		case syntax.WordHdoc:
			body = rd.Word
		case syntax.RdrOut, syntax.AppOut, syntax.RdrIn, syntax.RdrInOut, syntax.DplIn, syntax.DplOut, syntax.RdrClob,
			syntax.AppClob, syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob:
			continue
		}
		if w := readWord(body); w.ok {
			r.script(w.lit, depth+1)
		} else {
			r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
		}
		return
	}
	if s.piped {
		r.refuse(Unreadable{Reason: ReasonPipedScript, Command: name})
	}
}

// shellArgs reads a shell's options and first operand: whether -c makes
// the operand the script itself, and the operand, nil where there's none.
// It's false where a word before the operand is computed, so what the
// options say can't be told.
func shellArgs(args []word) (inline bool, operand *word, ok bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case !a.ok:
			return inline, nil, false
		case a.lit == "--" || a.lit == "-":
			if i+1 < len(args) {
				return inline, &args[i+1], true
			}
			return inline, nil, true
		case a.lit == "--rcfile" || a.lit == "--init-file":
			i++
		case strings.HasPrefix(a.lit, "--"):
		case strings.HasPrefix(a.lit, "-") || strings.HasPrefix(a.lit, "+"):
			inline = inline || a.lit[0] == '-' && strings.Contains(a.lit, "c")
			if strings.ContainsAny(a.lit[1:], "oO") {
				i++
			}
		default:
			return inline, &args[i], true
		}
	}
	return inline, nil, true
}
