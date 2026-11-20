package hook

import (
	"path"
	"slices"
	"strings"
)

// The kinds of command the hook tells apart, beside the guarded tools,
// terrace, the shells and the shell's own commands that run code: the
// runners it knows, which it reads exactly; the commands it knows only
// read, whose words are data; and the rest, each read from every word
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
		"date", "sleep", "uniq", "cut", "tr", "column", "fd", "shasum", "md5", "xxd", "od", "nl", "pushd", "popd")
	// movers change the folder the rest of the line runs in.
	movers = set("cd", "pushd", "popd")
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
	defer func(n int) { r.ownFolder = n }(r.ownFolder)
	for len(s.words) > 0 && r.note(suffix{&s.words[0], len(s.words)}) {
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
		r.moved = r.moved || movers[name]
		if ownFolder(name, args.words) {
			r.ownFolder++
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

// suffix is a statement's words from one on, as noted once read: an
// unknown command's words are read from each word that may start a
// command, and a command among them may be another such.
type suffix struct {
	first *word
	n     int
}

// next is the command name, a command neither guarded nor a shell, runs
// from args, its words, and false where it runs none the hook reads, or
// reads them here: a runner's as it reads it, none of a command that only
// reads but those git and fd run, and for any other, as scan reads it.
func (r *reader) next(name string, args statement, depth int) (statement, bool) {
	switch {
	case runners[name]:
		return r.wrapped(name, args, depth)
	case name == "git":
		r.gitRuns(args, depth)
	case name == "fd":
		r.fdRuns(args, depth)
	case !readOnly[name]:
		r.scan(name, args, depth)
	}
	return statement{}, false
}

// scan reads an unknown command's words as commands it may run: from
// every word naming a guarded tool, terrace or a shell, and every word
// after a --, each its own command. A word of several that a guarded
// tool, terrace or a shell leads is read as a script it may run, but only
// for a refused tool or approve it tells for certain: it may be no script
// at all, as awk's.
func (r *reader) scan(name string, args statement, depth int) {
	for i, a := range args.words {
		switch {
		case i > 0 && args.words[i-1].named("--"), namesCode(a):
			r.run(args.from(i), depth)
		case !a.ok:
		case strings.ContainsAny(a.lit, " \t\n"):
			if f := strings.Fields(a.lit); len(f) > 0 && runsCode(commandName(f[0])) {
				r.speculate(a.lit, args.in, depth)
			}
		}
	}
}

// speculate reads src as a script some command may run, its stdin in,
// keeping only the refused tools and approves it tells.
func (r *reader) speculate(src string, in input, depth int) {
	sub := reader{at: r.at, moved: r.moved, ownFolder: r.ownFolder}
	sub.script(src, in, depth+1)
	for _, f := range sub.refusals {
		switch f.(type) {
		case ToolCommand, ApproveForm:
			r.refuse(f)
		}
	}
}

// ownFolder reports whether the command name runs in a folder its words
// name, as git -C, env -C, sudo -D and mise -C do, among the options
// before its command.
func ownFolder(name string, args []word) bool {
	var short string
	var long []string
	switch name {
	case "git":
		short, long = "C", []string{"work-tree", "git-dir"}
	case "env":
		short, long = "C", []string{"chdir"}
	case "sudo":
		short, long = "D", []string{"chdir"}
	case "mise":
		short, long = "C", []string{"cd"}
	default:
		return false
	}
	for i, a := range args {
		if !a.option() && (i == 0 || !args[i-1].option()) {
			return false
		}
		opt, _, _ := strings.Cut(strings.TrimPrefix(a.text, "--"), "=")
		if strings.HasPrefix(a.text, "--") && slices.Contains(long, opt) ||
			!strings.HasPrefix(a.text, "--") && strings.HasPrefix(a.text, "-"+short) {
			return true
		}
	}
	return false
}

// commandName is the command a word names: its last path element, past
// zsh's = expansion, which runs a command by its path, and an image's tag
// or digest, as a container runs it, in lower case, as macOS's file
// system finds it.
func commandName(lit string) string {
	name := path.Base(strings.TrimPrefix(lit, "="))
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	return strings.ToLower(name)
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
