package hook

import (
	"path"
	"slices"
	"strings"
)

// The kinds of command the hook tells apart, beside the guarded tools,
// terrace, the shells and the shell's own commands that run code: the
// runners it knows, which it reads exactly; the commands it knows only
// read, whose words are data; and the rest, each read from its first word
// that names a guarded tool, terrace or a shell, failing closed.
var (
	// runners run another command, each read by wrapped.
	runners = set("builtin", "command", "exec", "nohup", "nice", "time", "timeout", "xargs", "env", "sudo", "mise",
		"go", "find", "parallel", "noglob", "nocorrect", "-")
	// wordRunners run the command their words name: past xargs, with none
	// of their own, they run xargs' words.
	wordRunners = set("builtin", "command", "exec", "nohup", "nice", "time", "timeout", "env", "sudo", "noglob", "nocorrect", "-")
	// readOnly are the commands whose words are data, and that write no
	// file they name; git's commands that run others are read apart.
	readOnly = set("echo", "printf", "grep", "egrep", "fgrep", "rg", "ag", "git", "gh", "which", "type", "whence", "where",
		"man", "cat", "less", "more", "bat", "head", "tail", "ls", "tree", "jq", "wc", "file", "stat", "cd", "pwd", "test", "[",
		"true", "false", "diff", "cmp", "du", "basename", "dirname", "realpath", "readlink", "ps", "pgrep", "pkill", "kill",
		"date", "sleep", "uniq", "cut", "tr", "column")
	// codeBuiltins are the shell's own commands that run code from their
	// words.
	codeBuiltins = set("eval", "source", ".", "trap", "alias")
)

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// run reads the command s runs, named by its first word, and the command
// each runner there runs in turn. Past xargs, a guarded tool, terrace or
// a shell runs words that can't be told, and a writer writes files that
// can't be told. A command that's neither a writer the hook knows, a
// runner, nor one that only reads asks about a guarded file among its
// operands.
func (r *reader) run(s statement, depth int) {
	fed := false
	for len(s.words) > 0 {
		r.pin(s.words)
		w := s.words[0]
		if !w.ok || w.glob || w.brace {
			r.refuse(Unreadable{Reason: ReasonComputedCommand, Command: w.text})
			return
		}
		name, args := commandName(w.lit), s.from(1)
		if fed && runsCode(name) {
			r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
			return
		}
		if i := slices.IndexFunc(args.words, namesCode); fed && !readOnly[name] && i >= 0 {
			r.refuse(Unreadable{Reason: ReasonXargs, Command: commandName(args.words[i].lit)})
			return
		}
		switch {
		case guardedTools[name]:
			r.tool(name, args.words)
			next, ok := terragruntExec(name, args)
			if !ok {
				return
			}
			s = next
			continue
		case name == "terrace":
			r.terrace(args.words)
			return
		case shells[name]:
			r.shell(name, args, depth)
			return
		case codeBuiltins[name]:
			r.builtin(name, args, depth)
			return
		}
		written := args.words
		if fed {
			written = append(slices.Clone(written), anyFile)
		}
		if !r.writer(name, written) && !runners[name] && !readOnly[name] {
			r.operandWrites(args.words)
		}
		next, ok := r.next(name, args, depth)
		if fed && wordRunners[name] && (!ok || len(next.words) == 0) {
			r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
		}
		if !ok {
			return
		}
		fed = fed || name == "xargs"
		s = next
	}
}

// next is the command name, a command neither guarded nor a shell, runs
// from args, its words, and false where it runs none the hook reads: a
// runner's as it reads it, none of a command that only reads, and for any
// other, its first word that names a guarded tool, terrace or a shell, or
// the word after its --.
func (r *reader) next(name string, args statement, depth int) (statement, bool) {
	switch {
	case runners[name]:
		return r.wrapped(name, args, depth)
	case readOnly[name]:
		if name == "git" {
			r.gitRuns(args, depth)
		}
		return statement{}, false
	}
	return r.scan(name, args, depth)
}

// scan is where an unknown command's words run a command the hook reads:
// its first word naming a guarded tool, terrace or a shell, or a literal
// word after --, read as a command. A word of several that a guarded
// tool, terrace or a shell leads is read as a script.
func (r *reader) scan(name string, args statement, depth int) (statement, bool) {
	for i, a := range args.words {
		switch {
		case !a.ok:
		case i > 0 && args.words[i-1].named("--"):
			return args.from(i), true
		case namesCode(a):
			return args.from(i), true
		case strings.ContainsAny(a.lit, " \t\n"):
			if f := strings.Fields(a.lit); len(f) > 0 && runsCode(commandName(f[0])) {
				r.inline(name, a, args.in, depth)
			}
		}
	}
	return statement{}, false
}

// commandName is the command a word names: its last path element, past
// zsh's = expansion, which runs a command by its path, in lower case, as
// macOS's file system finds it.
func commandName(lit string) string {
	return strings.ToLower(path.Base(strings.TrimPrefix(lit, "=")))
}

// namesCode reports whether w names a command runsCode reads, which past
// xargs, any word of a command but one that only reads may run.
func namesCode(w word) bool { return w.ok && !w.glob && runsCode(commandName(w.lit)) }

// runsCode reports whether the command name runs what the hook reads: a
// guarded tool, terrace, or a shell.
func runsCode(name string) bool { return guardedTools[name] || name == "terrace" || shells[name] }

// pin refuses a statement that gives terrace approve or approve's
// --question, which only the hook pins, whatever runs it (5.6.4, 5.6.5): a
// word naming terrace, or the program go run builds, with approve or a
// word led by --question after it.
func (r *reader) pin(ws []word) {
	for i := range ws {
		if !names(ws[i], "terrace") && !goProgram(ws, i) {
			continue
		}
		for _, w := range ws[i+1:] {
			if w.named("approve") || strings.HasPrefix(w.head, "--question") {
				r.refuse(ApproveForm{Code: codeAfterApprove(ws[i+1:])})
				return
			}
		}
		return
	}
}

// names reports whether w names the command name: as its last path
// element, or as a glob that may match it.
func names(w word, name string) bool {
	if w.glob {
		return matchesAny(strings.ToLower(path.Base(w.text)), []string{name})
	}
	return w.ok && commandName(w.lit) == name
}

// goProgram reports whether ws[i] is the program `go run` builds there:
// the first word after go run that isn't an option.
func goProgram(ws []word, i int) bool {
	if ws[i].option() {
		return false
	}
	for j := i - 1; j >= 1; j-- {
		if ws[j].named("run") && names(ws[j-1], "go") {
			return true
		}
		if !ws[j].option() {
			return false
		}
	}
	return false
}

// terragruntExec is the command `terragrunt exec` runs from args, the
// tool's words, past exec's options and its --; false where they run
// none.
func terragruntExec(name string, args statement) (statement, bool) {
	if name != "terragrunt" {
		return statement{}, false
	}
	i := slices.IndexFunc(args.words, func(a word) bool { return a.named("exec") })
	if i < 0 {
		return statement{}, false
	}
	return afterOptions(args.from(i+1), "", nil)
}
