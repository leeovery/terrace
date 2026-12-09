package hook

import (
	"path"
	"regexp"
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
		"date", "sleep", "uniq", "cut", "tr", "column", "fd", "shasum", "md5", "od", "nl", "pushd", "popd")
	// dataWriters write the files their words name, and run none of them.
	dataWriters = set("rm", "cp", "mv", "ln", "mkdir", "touch", "chmod", "install", "ditto", "truncate", "tee", "dd")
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
	defer func(cmd []string) { r.cmd = cmd }(r.cmd)
	for len(s.words) > 0 && r.note(suffix{&s.words[0], len(s.words), r.told > 0}) {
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
		if fed && !readOnly[name] {
			if i := slices.IndexFunc(args.words, namesCode); i >= 0 {
				r.refuse(Unreadable{Reason: ReasonXargs, Command: commandName(args.words[i].lit)})
				return
			}
		}
		switch {
		case guardedTools[name]:
			exec := r.tool(name, args.words)
			if exec < 0 {
				return
			}
			next, ok := afterOptions(args.from(exec+1), "", nil)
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
		if movers[name] {
			r.move(name, args.words)
		}
		if folders, ok := ownFolder(name, args.words); ok {
			r.runIn(folders)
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

// suffix is a statement's words from one on, as noted once read, and
// whether under a told read: an unknown command's words are read from
// each word that may start a command, and a command among them may be
// another such.
type suffix struct {
	first *word
	n     int
	told  bool
}

// gitVariable matches an assignment that sets where git finds its repo or
// work tree: its head, as env takes it.
var gitVariable = regexp.MustCompile(`^(GIT_DIR|GIT_WORK_TREE)=`)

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
	case !readOnly[name] && !dataWriters[name]:
		r.scan(args, depth)
	}
	return statement{}, false
}

// scanned is a word an unknown command's words were read from, and
// whether under a told read: a command among them reads the words after
// it, so a read of them stops at a word read before.
type scanned struct {
	w    *word
	told bool
}

// scan reads an unknown command's words as commands it may run: from the
// word after its first -- that may start one, read as its own command,
// whose words after a later -- are its own; and, keeping only the
// refusals told for certain, from every word naming a guarded tool,
// terrace or a shell, and every word of several, read as a script it may
// run, as quote reads it: either may be no command at all, as an
// installer's name for a tool, or awk's script.
func (r *reader) scan(args statement, depth int) {
	started := false
	for i := range args.words {
		a := &args.words[i]
		if !r.note(scanned{a, r.told > 0}) {
			return
		}
		switch {
		case !started && i > 0 && args.words[i-1].named("--") && startsCommand(args.words, i):
			started = true
			r.run(args.from(i), depth)
		case namesCode(*a):
			r.told++
			r.run(args.from(i), depth)
			r.told--
		case a.ok && strings.ContainsAny(a.lit, " \t\n"):
			r.quote(a.lit, args.in, depth)
		}
	}
}

// startsCommand reports whether ws[i], a word after --, may start a
// command: not an option, nor a computed word alone at the end, as a file
// a test runner is handed.
func startsCommand(ws []word, i int) bool {
	a := ws[i]
	return !strings.HasPrefix(a.head, "-") && (a.ok && !a.glob && !a.brace || i+1 < len(ws))
}

// speculate reads src as a script some command may run, its stdin in,
// keeping only the refusals it tells for certain.
func (r *reader) speculate(src string, in input, depth int) {
	r.told++
	r.script(src, in, depth+1)
	r.told--
}

// quote reads src, a word of several an unknown command may run as a
// script, as speculate does, but asking git nothing, and failing closed
// on no git command: such a word is more often prose, as a title, that
// names git's commands. What the script would do to the folders the line
// is in and to git's state, it does in a process of its own.
func (r *reader) quote(src string, in input, depth int) {
	git, line := r.gitState, r.line
	r.quoted++
	r.speculate(src, in, depth)
	r.quoted--
	r.gitState, r.line = git, line
	r.gen++
}

// commandName is the command a word names: its last path element, past
// zsh's = expansion, which runs a command by its path, and an image's tag
// or digest, as a container runs it, in lower case, as macOS's file
// system finds it; OpenTofu's image runs tofu.
func commandName(lit string) string {
	name := path.Base(strings.TrimPrefix(lit, "="))
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	name = strings.ToLower(name)
	if name == "opentofu" {
		return "tofu"
	}
	return name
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
	if !r.note(pinned{&ws[0]}) {
		return
	}
	for i := range ws {
		r.note(pinned{&ws[i]})
		if !names(ws[i], "terrace") && !goProgram(ws, i) {
			continue
		}
		args := ws[i+1:]
		approve := slices.ContainsFunc(args, func(w word) bool { return w.named("approve") })
		question := slices.ContainsFunc(args, isQuestion)
		if approve || question {
			mayApprove := slices.ContainsFunc(args, func(w word) bool { return (!w.ok || w.glob) && !isQuestion(w) })
			r.refuse(ApproveForm{Code: codeAfterApprove(args), Approve: approve || mayApprove, Question: question})
		}
		return
	}
}

// isQuestion reports whether w is approve's --question, or its value
// given with it.
func isQuestion(w word) bool { return strings.HasPrefix(w.head, "--question") }

// pinned is a word pin has read, as among a statement's words: what's
// left of them from it holds nothing pin hasn't read.
type pinned struct{ w *word }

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
