package hook

import (
	"regexp"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// wrapped is the command the runner name runs from s, its words, and false
// where it runs none, or none the hook can tell, or the runner is read
// here whole.
func (r *reader) wrapped(name string, s statement, depth int) (statement, bool) {
	switch name {
	case "builtin", "noglob", "nocorrect", "-":
		return s, true
	case "command", "nohup":
		return afterOptions(s, "", nil)
	case "exec":
		return afterOptions(s, "a", nil)
	case "nice":
		return afterOptions(s, "n", []string{"adjustment"})
	case "time":
		return afterOptions(s, "o", []string{"output", "format"})
	case "timeout":
		after, ok := afterOptions(s, "sk", []string{"signal", "kill-after"})
		if !ok {
			return statement{}, false
		}
		return afterOptions(after.from(1), "", nil)
	case "xargs":
		return afterOptions(s, "EILnPsdaRJS", []string{"arg-file", "delimiter", "max-args", "max-procs", "max-chars", "max-lines", "process-slot-var"})
	case "env":
		return r.env(s, depth)
	case "sudo":
		return r.sudo(s, depth)
	case "mise":
		return r.mise(s, depth)
	case "go":
		return goRun(s)
	case "find":
		r.find(s, depth)
	case "parallel":
		r.parallel(s, depth)
	}
	return statement{}, false
}

// afterOptions is s from its first word that isn't an option, past -- where
// that ends them: valued are the short options that take the next word as
// their value, long the long ones. A computed word ends the options, so is
// read as the command.
func afterOptions(s statement, valued string, long []string) (statement, bool) {
	for i := 0; i < len(s.words); i++ {
		a := s.words[i]
		switch {
		case !a.option() || a.lit == "-":
			return s.from(i), true
		case a.lit == "--":
			return s.from(i + 1), true
		case takesValue(a.lit, valued, long):
			i++
		}
	}
	return statement{}, false
}

// takesValue reports whether opt, an option, takes the next word as its
// value: a long one in long with no = in it, or a cluster of short ones
// whose first in valued ends it.
func takesValue(opt, valued string, long []string) bool {
	if name, ok := strings.CutPrefix(opt, "--"); ok {
		return !strings.Contains(name, "=") && slices.Contains(long, name)
	}
	return valueAt(opt, valued) == len(opt)-1
}

// valueAt is where in opt, a cluster of short options led by -, the first
// that takes a value stands, -1 where none does.
func valueAt(opt, valued string) int {
	for j := 1; j < len(opt); j++ {
		if strings.IndexByte(valued, opt[j]) >= 0 {
			return j
		}
	}
	return -1
}

// assignment matches a word that sets a variable, as env and sudo take
// before their command: its head, the part that's certain.
var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// env is the command env runs from s, its words, past its options and the
// variables it sets. The string -S splits stands in its place as the
// words it splits into, and env's options go on from them.
func (r *reader) env(s statement, depth int) (statement, bool) {
	ws := s.words
	for i := 0; i < len(ws); i++ {
		a := ws[i]
		long, isLong := strings.CutPrefix(a.lit, "--")
		var split word
		var splits bool
		switch {
		case assignment.MatchString(a.head):
			r.gitState.away = r.gitState.away || gitVariable.MatchString(a.head)
		case !a.option():
			return statement{words: ws[i:], in: s.in}, true
		case a.lit == "--":
			return statement{words: ws[i+1:], in: s.in}, true
		case a.lit == "-":
		case isLong && strings.HasPrefix(long, "split-string"):
			split, splits = optionValue(ws, &i, strings.TrimPrefix(long, "split-string"), "=")
		case isLong:
			if !strings.Contains(long, "=") && (long == "unset" || long == "chdir") {
				i++
			}
		default:
			if j := valueAt(a.lit, "uCPS"); j >= 0 {
				value, ok := optionValue(ws, &i, a.lit[j+1:], "")
				split, splits = value, ok && a.lit[j] == 'S'
			}
		}
		if !splits {
			continue
		}
		words, ok := splitString(split)
		if !ok {
			r.refuse(Unreadable{Reason: ReasonComputedScript, Command: "env"})
			return statement{}, false
		}
		ws = slices.Concat(words, ws[i+1:])
		i = -1
	}
	return statement{}, false
}

// splitString is the words env -S splits w into, as the shell would split
// them, false where w is computed or splits into more than a command's
// words.
func splitString(w word) ([]word, bool) {
	if !w.ok {
		return nil, false
	}
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(w.lit), "")
	if err != nil || len(f.Stmts) > 1 {
		return nil, false
	}
	if len(f.Stmts) == 0 {
		return nil, true
	}
	call, ok := f.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok || len(f.Stmts[0].Redirs) > 0 || len(call.Assigns) > 0 {
		return nil, false
	}
	return readWords(call.Args), true
}

// optionValue is the value of the option at (*i), rest being what follows
// its name in its word, led by sep where the value is given there; the
// next word, *i moved past it, where rest is empty; false where there's
// none.
func optionValue(ws []word, i *int, rest, sep string) (word, bool) {
	if v, ok := strings.CutPrefix(rest, sep); ok && rest != "" {
		return word{lit: v, ok: true, text: v, head: v}, true
	}
	if *i+1 < len(ws) {
		*i++
		return ws[*i], true
	}
	return word{}, false
}

// sudo is the command sudo runs from s, its words. With -s or -i and no
// command, it runs a shell, which reads its script from stdin.
func (r *reader) sudo(s statement, depth int) (statement, bool) {
	const valued = "ugCDhpRrtTU"
	long := []string{"user", "group", "close-from", "chdir", "host", "prompt", "chroot", "role", "type", "command-timeout", "other-user"}
	shell := false
	for i := 0; i < len(s.words); i++ {
		a := s.words[i]
		switch {
		case assignment.MatchString(a.head):
			r.gitState.away = r.gitState.away || gitVariable.MatchString(a.head)
		case !a.option():
			return s.from(i), true
		case a.lit == "--":
			if i+1 < len(s.words) {
				return s.from(i + 1), true
			}
		case a.lit == "--shell" || a.lit == "--login":
			shell = true
		case strings.HasPrefix(a.lit, "--"):
			if takesValue(a.lit, valued, long) {
				i++
			}
		default:
			flags := a.lit
			if j := valueAt(a.lit, valued); j >= 0 {
				flags = a.lit[:j]
			}
			shell = shell || strings.ContainsAny(flags, "si")
			if takesValue(a.lit, valued, long) {
				i++
			}
		}
	}
	if shell {
		r.stdinScript("sudo", s.in, depth)
	}
	return statement{}, false
}

// mise is the command `mise exec` or `mise x` runs from s, its words: the
// one after --, or the script -c gives. With neither, it runs a shell.
func (r *reader) mise(s statement, depth int) (statement, bool) {
	sub, ok := afterOptions(s, "CEj", []string{"cd", "env", "jobs"})
	if !ok || len(sub.words) == 0 || !sub.words[0].named("exec") && !sub.words[0].named("x") {
		return statement{}, false
	}
	ws := sub.words
	for i := 1; i < len(ws); i++ {
		a := ws[i]
		switch {
		case a.named("--"):
			return sub.from(i + 1), true
		case a.named("-c") || a.named("--command"):
			if script, ok := optionValue(ws, &i, "", ""); ok {
				r.inline("mise", script, s.in, depth)
			}
			return statement{}, false
		case a.ok && strings.HasPrefix(a.lit, "--command="):
			r.inline("mise", word{lit: strings.TrimPrefix(a.lit, "--command="), ok: true}, s.in, depth)
			return statement{}, false
		}
	}
	r.stdinScript("mise", s.in, depth)
	return statement{}, false
}

// goRun is the command `go run` runs from s, go's words: the package it
// builds, named by its last element, past any @version.
func goRun(s statement) (statement, bool) {
	if len(s.words) == 0 || !s.words[0].named("run") {
		return statement{}, false
	}
	valued := []string{"C", "exec", "tags", "ldflags", "gcflags", "asmflags", "mod", "modfile", "overlay", "p", "pkgdir", "toolexec", "buildmode", "compiler", "installsuffix", "coverpkg", "covermode", "pgo"}
	ws := s.words[1:]
	for i := 0; i < len(ws); i++ {
		a := ws[i]
		if !a.option() {
			pkg := a
			pkg.lit, _, _ = strings.Cut(a.lit, "@")
			return statement{words: append([]word{pkg}, ws[i+1:]...), in: s.in}, true
		}
		if name := strings.TrimLeft(a.lit, "-"); !strings.Contains(name, "=") && slices.Contains(valued, name) {
			i++
		}
	}
	return statement{}, false
}

// find reads each command find's -exec, -execdir, -ok and -okdir run, each
// up to its ; or +, and its -delete as an rm of what it finds. The {} find
// puts a path in for is any file its names may match.
func (r *reader) find(s statement, depth int) {
	ws := s.words
	found := foundBy(ws)
	for i := 0; i < len(ws); i++ {
		if ws[i].named("-delete") {
			r.writer("rm", []word{found})
		}
		if !ws[i].named("-exec") && !ws[i].named("-execdir") && !ws[i].named("-ok") && !ws[i].named("-okdir") {
			continue
		}
		var command []word
		for i++; i < len(ws) && !ws[i].named(";") && !ws[i].named("+"); i++ {
			w := ws[i]
			if w.named("{}") {
				w = found
			}
			command = append(command, w)
		}
		r.run(statement{words: command, in: s.in}, depth)
	}
}

// anyFile is a word that may name any file, as what xargs feeds a command.
var anyFile = word{lit: "*", ok: true, glob: true, found: true, text: "*", head: "*"}

// foundBy is the word for each path find finds, by its words: the files
// its -name and -path tests may match, any file where anything else may
// decide, as an operator, a computed test or a regex.
func foundBy(ws []word) word {
	found := anyFile
	for i := 0; i < len(ws); i++ {
		switch a := ws[i]; {
		case !a.ok, a.named("!"), a.named("-not"), a.named("-o"), a.named("-or"), a.named("-regex"), a.named("-iregex"):
			return anyFile
		case i+1 < len(ws) && (a.named("-name") || a.named("-iname") || a.named("-path") || a.named("-ipath") || a.named("-wholename")):
			i++
			if !ws[i].ok {
				return anyFile
			}
			found.findTests = append(found.findTests, findTest{pattern: ws[i].lit, path: !strings.HasSuffix(a.lit, "name") || a.lit == "-wholename", fold: strings.HasPrefix(a.lit, "-i")})
		}
	}
	return found
}

// parallel refuses a guarded tool, terrace or a shell that GNU parallel
// may run among its words, as the command or as an input it runs, each
// taking words of parallel's own; with no command, it runs the lines of
// its stdin.
func (r *reader) parallel(s statement, depth int) {
	command := false
	for _, w := range s.words {
		for f := range strings.FieldsSeq(w.text) {
			if name := commandName(f); runsCode(name) {
				r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
				return
			}
		}
		command = command || !w.option() && strings.Trim(w.text, "0123456789") != ""
	}
	if !command {
		r.stdinScript("parallel", s.in, depth)
	}
}

// builtin reads the shell's own commands that run code from their words:
// eval, source, trap and alias.
func (r *reader) builtin(name string, s statement, depth int) {
	switch name {
	case "eval":
		src, ok := joined(s.words)
		r.inline(name, word{lit: src, ok: ok}, s.in, depth)
	case "source", ".":
		r.source(name, s, depth)
	case "trap":
		r.trap(s, depth)
	case "alias":
		for _, a := range s.words {
			if _, value, ok := strings.Cut(a.lit, "="); ok && a.ok {
				r.script(value, s.in, depth+1)
			}
		}
	}
}

// source reads what source runs: stdin, where it's named as the file, and
// a substitution it can't.
func (r *reader) source(name string, s statement, depth int) {
	if len(s.words) == 0 {
		return
	}
	switch file := s.words[0]; {
	case file.subst:
		r.refuse(Unreadable{Reason: ReasonComputedScript, Command: name})
	case readsStdin(file):
		r.stdinScript(name, s.in, depth)
	}
}

// trap reads the script trap runs on a signal: its first word, past --,
// but for - and trap's options, which set none.
func (r *reader) trap(s statement, depth int) {
	ws := s.words
	if len(ws) > 0 && ws[0].named("--") {
		ws = ws[1:]
	}
	if len(ws) == 0 || ws[0].named("-") || ws[0].named("-p") || ws[0].named("-l") || ws[0].named("-P") {
		return
	}
	r.inline("trap", ws[0], s.in, depth)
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

// readsStdin reports whether w names the file of a process's own stdin.
func readsStdin(w word) bool { return w.named("/dev/stdin") || w.named("/dev/fd/0") }

// gitRuns reads the commands git runs from its words: bisect run's, and
// the scripts of submodule foreach, rebase --exec, filter-branch's
// filters and difftool's --extcmd; and, keeping only the refusals told
// for certain, the value of each setting -c gives, which may be a command
// git runs, as a pager's, or an alias's past its !.
func (r *reader) gitRuns(args statement, depth int) {
	sub, rest := gitCommand(args.words)
	ws := args.words
	for i := 0; i+1 < len(ws) && ws[i].option(); i++ {
		if !takesValue(ws[i].lit, "Cc", gitValuedOptions) {
			continue
		}
		i++
		if _, value, ok := strings.Cut(ws[i].lit, "="); ok && ws[i].ok && ws[i-1].named("-c") {
			r.speculate(strings.TrimPrefix(value, "!"), args.in, depth)
		}
	}
	switch sub {
	case "bisect":
		if len(rest) > 0 && rest[0].named("run") {
			r.run(statement{words: rest[1:], in: args.in}, depth)
		}
	case "submodule":
		if i := slices.IndexFunc(rest, func(a word) bool { return a.named("foreach") }); i >= 0 {
			ops := operands(rest[i+1:])
			src, ok := joined(ops)
			r.inline("git", word{lit: src, ok: ok}, args.in, depth)
		}
	case "rebase", "filter-branch", "difftool", "mergetool":
		for i := 0; i < len(rest); i++ {
			if script, ok := gitScript(sub, rest, &i); ok {
				r.inline("git", script, args.in, depth)
			}
		}
	}
}

// gitScript is the script the option at ws[*i] of git's command sub gives
// to run, *i moved past a value it takes from the next word: the long
// option's, after = or the next word, or -x's, in a cluster of options
// that take no value, from the rest of the word or the next word.
func gitScript(sub string, ws []word, i *int) (word, bool) {
	a := ws[*i]
	if !a.ok {
		return word{}, false
	}
	if name, value, given := strings.Cut(a.lit, "="); strings.HasPrefix(name, "--") {
		if !gitScriptOption(sub, name) {
			return word{}, false
		}
		if given {
			return word{lit: value, ok: true}, true
		}
		return optionValue(ws, i, "", "")
	}
	if sub == "filter-branch" || !strings.HasPrefix(a.lit, "-") {
		return word{}, false
	}
	at := strings.IndexByte(a.lit, 'x')
	if at < 1 || strings.ContainsAny(a.lit[1:at], gitValued[sub]) {
		return word{}, false
	}
	if rest := a.lit[at+1:]; rest != "" {
		return word{lit: rest, ok: true}, true
	}
	return optionValue(ws, i, "", "")
}

// gitValued are the short options of git's commands that run a script that
// take a value, which ends a cluster of options.
var gitValued = map[string]string{"rebase": "sXC", "difftool": "t", "mergetool": "tO"}

// gitScriptOption reports whether the long option name of git's command
// sub takes a script it runs.
func gitScriptOption(sub, name string) bool {
	switch sub {
	case "rebase":
		return name == "--exec"
	case "filter-branch":
		return strings.HasSuffix(name, "-filter") || name == "--setup"
	}
	return name == "--extcmd"
}

// fdRuns reads the command fd runs on what it finds, after -x or -X, its
// placeholders any file found; with none, fd puts the file at its end.
func (r *reader) fdRuns(args statement, depth int) {
	i := slices.IndexFunc(args.words, func(a word) bool {
		return a.named("-x") || a.named("--exec") || a.named("-X") || a.named("--exec-batch")
	})
	if i < 0 {
		return
	}
	command := slices.Clone(args.words[i+1:])
	placed := false
	for j, w := range command {
		if w.ok && strings.HasPrefix(w.lit, "{") && strings.HasSuffix(w.lit, "}") {
			command[j], placed = anyFile, true
		}
	}
	if !placed {
		command = append(command, anyFile)
	}
	r.run(statement{words: command, in: args.in}, depth)
}
