// Package hook reads a shell command line the agent would run, for
// terrace's PreToolUse hook in Claude Code (spec 5.6): the raw applies,
// destroys and state writes of Terragrunt, OpenTofu and Terraform it
// refuses, the `terrace approve` it passes to Claude Code's prompt only in
// the one form the ask rule matches, the writes to terrace's and Claude
// Code's files it asks about, and the lines it can't read, which it
// refuses. It reads every command the line would run: pipelines, lists,
// subshells, substitutions, the scripts given to a shell, to eval or on a
// shell's stdin, and the command a wrapper such as env, command, exec,
// sudo, timeout, `mise exec` or `find -exec` runs. A command it doesn't
// know is read from every word that may start one, but for the refusals
// it tells for certain, from a word that may be no command at all; a
// command that only reads, as echo or grep, runs nothing among its words.
// It reads each path from every folder the line may be in, as cd leaves
// it. What git alone can tell a git command writes, it leaves a question
// for git.
package hook

import (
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
	// line names them, or for a glob or a git restore, the files it may
	// reach (5.6.8).
	Writes []string
	// Git are what the line's git commands may write that only git can
	// tell: each a question whose answer, the guarded files git names, the
	// line may write too.
	Git []GitQuestion
}

// GitQuestion asks git, run in the folder Dir, which guarded files a git
// command the line runs writes, as its Kind asks.
type GitQuestion struct {
	Kind GitKind
	Dir  string
	// Rev is what Kind asks about: a revision range, a commit, or a patch
	// file.
	Rev string
	// From is the commit a GitCheckout or GitPull moves the work tree
	// from: HEAD, or the one an earlier git command of the line moved it
	// to, as it stands before the line.
	From string
	// Gate is a commit the question is asked only where it exists, empty
	// for none: where it doesn't, the command fails, writing nothing.
	Gate string
	// Specs are the pathspecs of the guarded files git is asked about, each
	// read from the top of Dir's work tree.
	Specs []string
	// Files are the guarded files the line may write where git can't
	// answer.
	Files []string
}

// Move is the revision range a move from From to Rev writes across: a
// GitCheckout's checkout of a commit, or a GitPull that rebases.
func (q GitQuestion) Move() string { return q.From + ".." + q.Rev }

// Merge is the revision range a GitPull that merges writes across: what
// Rev brings since it parted from From.
func (q GitQuestion) Merge() string { return q.From + "..." + q.Rev }

// GitKind is what a GitQuestion asks of git.
type GitKind int

// The questions the hook asks of git.
const (
	// GitDiffers: the files that differ across the revision range Rev,
	// which a move across it writes.
	GitDiffers GitKind = iota
	// GitChanged: the files whose content the work tree changes from the
	// commit Rev, which a move that discards its changes, or a restore from
	// Rev, writes.
	GitChanged
	// GitUnstaged: the files whose content the work tree changes from the
	// index, which a restore from the index writes.
	GitUnstaged
	// GitUntracked: the files git neither tracks nor ignores, which a
	// stash -u takes away.
	GitUntracked
	// GitOthers: the files git doesn't track, ignored ones too, which a
	// stash -a takes away.
	GitOthers
	// GitTree: the files of the commit Rev, as a stash's untracked files,
	// which its apply puts back.
	GitTree
	// GitCheckout: git checkout's lone operand Rev. Where it's a commit,
	// the checkout moves the work tree there from From, as Move gives;
	// where it's neither a commit nor a path git tracks, git may make a
	// branch of a remote's of that name, which writes Files.
	GitCheckout
	// GitApplies: the files the patch file Rev touches that Guarded tells.
	GitApplies
	// GitPull: a pull of the commit Rev onto From, which writes across
	// Move where git's config says the pull rebases, and Merge where it
	// merges.
	GitPull
)

// Refusal is one thing a command line runs that the hook refuses: a
// ToolCommand, an ApproveForm or an Unreadable.
type Refusal interface {
	refusal()
}

// ToolCommand is a raw tool command the hook refuses (5.6.3): the tool,
// as terraform, tofu or terragrunt, and its command, as apply, destroy,
// "apply -destroy", "state rm" or "init -migrate-state".
type ToolCommand struct {
	Tool, Command string
}

// ApproveForm is `terrace approve` in a form Claude Code's ask rule
// doesn't match, or terrace given approve's --question, which only the
// hook pins (5.6.4, 5.6.5).
type ApproveForm struct {
	// Code is the code approve names, empty where it names none that
	// reads as one.
	Code seam.Code
	// Approve is whether terrace's words name approve, or may, as a word
	// computed or globbed may; Question is whether they give --question.
	Approve, Question bool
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
	// ReasonComputedCommand: a command's name is computed, globbed or
	// braced, so any binary may run.
	ReasonComputedCommand Reason = "computed_command"
	// ReasonComputedScript: a script given to a shell, eval, source or
	// trap is computed.
	ReasonComputedScript Reason = "computed_script"
	// ReasonPipedScript: a shell reads its script from a pipe.
	ReasonPipedScript Reason = "piped_script"
	// ReasonComputedWords: a guarded tool's or terrace's words are
	// computed or globbed, so its command can't be told.
	ReasonComputedWords Reason = "computed_words"
	// ReasonXargs: a guarded tool, terrace or a shell takes words from
	// xargs or parallel.
	ReasonXargs Reason = "xargs"
	// ReasonGlobQualifier: a word holds an extended glob, which zsh reads
	// as a glob qualifier that may run a command.
	ReasonGlobQualifier Reason = "glob_qualifier"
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

// Place is where a command line runs: the folder it runs in, terrace's
// root, empty where it holds no terrace.hcl, and the top of the git work
// tree it runs in, each a physical path; Home, the person's home folder,
// which ~ names; and Settings, the other settings files Claude Code reads
// there, by their full paths. A path the line names is resolved against
// them, through Resolve where it's given; one the hook can't resolve is
// told by its name.
type Place struct {
	Cwd, Root, Top string
	Home           string
	Settings       []string
	// Resolve is an absolute path as the file system resolves it: the
	// links of its longest prefix that exists followed. Nil takes a path as
	// it's written.
	Resolve func(string) string
}

// Read is what the hook makes of the command line line, run at at.
func Read(line string, at Place) Verdict {
	if m := approveAlone.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		return Verdict{Approve: seam.Code(m[1])}
	}
	at.Settings = slices.DeleteFunc(slices.Clone(at.Settings), func(f string) bool {
		return at.Root != "" && slices.ContainsFunc(guardedFiles, func(g string) bool { return strings.EqualFold(f, at.Root+"/"+g) })
	})
	r := reader{at: at, line: []string{at.Cwd}, gitState: gitLine{head: startHead}}
	r.script(line, input{}, 0)
	return Verdict{Refusals: r.refusals, Writes: r.writes, Git: r.questions}
}

// reader gathers what a line's commands do that the hook refuses or asks
// about.
type reader struct {
	at        Place
	refusals  []Refusal
	writes    []string
	questions []GitQuestion
	// noted is each refusal, write, question and command read, so each is
	// noted once: a command may be read twice, as a wrapper's words and as
	// the script it runs, or as a word of another's.
	noted map[any]bool
	// line are the folders the line may be in, as cd leaves it, and cmd
	// the folders the command being read runs in, as git -C names, nil for
	// the line's: each a physical path, or empty where it's computed. gen
	// counts their changes.
	line, cmd []string
	gen       int
	// told is how many reads are under way that keep only the refusals
	// told for certain: of a command an unknown command's word may start,
	// or of a word that may be a script.
	told int
	// git is what the line's git commands have done that a later one's
	// questions turn on.
	gitState gitLine
	// quoted is how many reads are under way of a quoted word of several,
	// which ask git nothing: a word of prose often names git's commands.
	quoted int
	// realOf is each path real has resolved.
	realOf map[string]string
}

// asked is a GitQuestion as noted.
type asked struct {
	kind     GitKind
	dir, rev string
}

func (r *reader) ask(q GitQuestion) {
	if r.note(asked{q.Kind, q.Dir, q.Rev}) {
		r.questions = append(r.questions, q)
	}
}

// refuse notes f, but for what can't be told, under a told read.
func (r *reader) refuse(f Refusal) {
	if _, untold := f.(Unreadable); untold && r.told > 0 {
		return
	}
	if r.note(f) {
		r.refusals = append(r.refusals, f)
	}
}

func (r *reader) write(name string) {
	if r.note(name) {
		r.writes = append(r.writes, name)
	}
}

// note reports whether k is new to r, and notes it.
func (r *reader) note(k any) bool {
	if r.noted[k] {
		return false
	}
	if r.noted == nil {
		r.noted = map[any]bool{}
	}
	r.noted[k] = true
	return true
}

// script reads src, a script depth scripts deep whose stdin is in, every
// command in it.
func (r *reader) script(src string, in input, depth int) {
	if depth > maxDepth {
		r.refuse(Unreadable{Reason: ReasonNested})
		return
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(src), "")
	if err != nil {
		r.refuse(Unreadable{Reason: ReasonParse, Detail: err.Error()})
		return
	}
	ins := stdins(f, in)
	var nodes []syntax.Node
	var scopes [][]string
	syntax.Walk(f, func(n syntax.Node) bool {
		if n == nil {
			if ownProcess(nodes[len(nodes)-1]) {
				r.line, scopes = scopes[len(scopes)-1], scopes[:len(scopes)-1]
				r.gen++
			}
			nodes = nodes[:len(nodes)-1]
			return true
		}
		nodes = append(nodes, n)
		if ownProcess(n) {
			scopes = append(scopes, r.line)
		}
		switch n := n.(type) {
		case *syntax.Stmt:
			call, ok := n.Cmd.(*syntax.CallExpr)
			if !ok {
				return true
			}
			r.assigns(call.Assigns)
			if len(call.Args) > 0 {
				r.run(statement{words: readWords(call.Args), in: ins[n]}, depth)
			}
		case *syntax.DeclClause:
			r.assigns(n.Args)
		case *syntax.CoprocClause:
			// The parser reads `coproc cmd <<< x` as a coprocess named cmd
			// running nothing; bash runs cmd.
			if n.Name != nil && n.Stmt != nil && n.Stmt.Cmd == nil {
				r.run(statement{words: readWords([]*syntax.Word{n.Name}), in: ins[n.Stmt]}, depth)
			}
		case *syntax.Redirect:
			r.redirect(n)
		case *syntax.ExtGlob:
			r.refuse(Unreadable{Reason: ReasonGlobQualifier, Command: n.Op.String() + n.Pattern.Value + ")"})
		}
		return true
	})
}

// ownProcess reports whether n runs in a process of its own, a subshell or
// a substitution, so a cd within it leaves the line where it was.
func ownProcess(n syntax.Node) bool {
	switch n.(type) {
	case *syntax.Subshell, *syntax.CmdSubst, *syntax.ProcSubst:
		return true
	}
	return false
}

// assigns notes an assignment among as that sets where git finds its repo
// or work tree.
func (r *reader) assigns(as []*syntax.Assign) {
	for _, a := range as {
		if a.Name != nil && (a.Name.Value == "GIT_DIR" || a.Name.Value == "GIT_WORK_TREE") {
			r.gitState.away = true
		}
	}
}

// statement is a simple command's words, as from a command a wrapper
// runs, and where its stdin comes from.
type statement struct {
	words []word
	in    input
}

// from is s from its i-th word on.
func (s statement) from(i int) statement {
	if i >= len(s.words) {
		return statement{in: s.in}
	}
	return statement{words: s.words[i:], in: s.in}
}

// input is where a statement's stdin comes from.
type input struct {
	kind inputKind
	// script is the here-document or here-string a script kind is, where
	// scriptOK holds.
	script   string
	scriptOK bool
	// substituted is whether a file kind's name is a substitution.
	substituted bool
}

type inputKind int

const (
	// inputNone: what the command line's own stdin gives, which for the
	// agent's shell is nothing.
	inputNone inputKind = iota
	// inputScript: a here-document or here-string.
	inputScript
	// inputPipe: a pipe, a coprocess's, or a descriptor duplicated.
	inputPipe
	// inputFile: a file.
	inputFile
)

// stdins are where each statement of f takes its stdin from, outer being
// f's own: its own redirect, else the pipe it's at the end of, else the
// statement it's within, as a block, a subshell or a substitution.
func stdins(f *syntax.File, outer input) map[*syntax.Stmt]input {
	ins := map[*syntax.Stmt]input{}
	piped := map[*syntax.Stmt]bool{}
	var nodes []syntax.Node
	var within []*syntax.Stmt
	syntax.Walk(f, func(n syntax.Node) bool {
		if n == nil {
			if _, ok := nodes[len(nodes)-1].(*syntax.Stmt); ok {
				within = within[:len(within)-1]
			}
			nodes = nodes[:len(nodes)-1]
			return true
		}
		nodes = append(nodes, n)
		switch n := n.(type) {
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe || n.Op == syntax.PipeAll {
				piped[n.Y] = true
			}
		case *syntax.CoprocClause:
			piped[n.Stmt] = true
		case *syntax.ProcSubst:
			if n.Op == syntax.CmdOut {
				for _, s := range n.Stmts {
					piped[s] = true
				}
			}
		case *syntax.Stmt:
			in := outer
			if len(within) > 0 {
				in = ins[within[len(within)-1]]
			}
			if piped[n] {
				in = input{kind: inputPipe}
			}
			ins[n] = redirected(n.Redirs, in)
			within = append(within, n)
		}
		return true
	})
	return ins
}

// redirected is where stdin comes from past redirs, in where they don't
// redirect it: the last of them that does wins, as in a shell.
func redirected(redirs []*syntax.Redirect, in input) input {
	for _, rd := range redirs {
		if rd.N != nil && rd.N.Value != "0" {
			continue
		}
		switch rd.Op {
		case syntax.Hdoc, syntax.DashHdoc:
			in = input{kind: inputScript}
			in.script, in.scriptOK = hereDocument(rd.Hdoc)
		case syntax.WordHdoc:
			w := readWord(rd.Word)
			in = input{kind: inputScript, script: w.lit, scriptOK: w.ok}
		case syntax.RdrIn, syntax.RdrInOut:
			if w := readWord(rd.Word); !readsStdin(w) {
				in = input{kind: inputFile, substituted: w.subst}
			}
		case syntax.DplIn:
			switch readWord(rd.Word).text {
			case "0":
			case "-":
				in = input{kind: inputNone}
			default:
				in = input{kind: inputPipe}
			}
		case syntax.RdrOut, syntax.AppOut, syntax.DplOut, syntax.RdrClob, syntax.AppClob,
			syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob:
		}
	}
	return in
}

// hereDocument is a here-document's body as written, false where any of
// it expands.
func hereDocument(body *syntax.Word) (string, bool) {
	if body == nil {
		return "", true
	}
	var b strings.Builder
	for _, part := range body.Parts {
		lit, ok := part.(*syntax.Lit)
		if !ok {
			return "", false
		}
		b.WriteString(lit.Value)
	}
	return b.String(), true
}

// stdinScript reads the script the command name reads from in, its
// stdin: a here-document or here-string the hook reads, a pipe or a
// substituted file it can't, or a file of the shell's to read.
func (r *reader) stdinScript(name string, in input, depth int) {
	switch {
	case in.kind == inputScript && in.scriptOK:
		r.script(in.script, input{}, depth+1)
	case in.kind == inputScript, in.kind == inputFile && in.substituted:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case in.kind == inputPipe:
		r.refuse(Unreadable{Reason: ReasonPipedScript, Command: name})
	}
}

// inline reads script, the script a command gives on its line, as sh -c
// does, its stdin in.
func (r *reader) inline(name string, script word, in input, depth int) {
	if !script.ok {
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
		return
	}
	r.script(script.lit, in, depth+1)
}
