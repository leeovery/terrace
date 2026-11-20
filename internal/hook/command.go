package hook

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// run reads the command s runs, named by its first word, and through each
// wrapper there, the command that wrapper runs in turn. Past xargs, a
// guarded tool, terrace or a shell runs words that can't be told.
func (r *reader) run(s statement, depth int) {
	fed := false
	for len(s.words) > 0 {
		w := s.words[0]
		if !w.ok || w.glob || w.brace {
			r.refuse(Unreadable{Reason: ReasonComputedCommand, Command: w.text})
			return
		}
		name, args := commandName(w.lit), s.from(1)
		switch {
		case fed && runsCode(name):
			r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
			return
		case guardedTools[name]:
			r.tool(name, args.words)
			return
		case name == "terrace":
			r.terrace(args.words)
			return
		case shells[name]:
			r.shell(name, args, depth)
			return
		}
		r.builtin(name, args, depth)
		r.writer(name, args.words)
		next, ok := r.wrapped(name, args, depth)
		if !ok {
			return
		}
		fed = fed || name == "xargs"
		s = next
	}
}

// commandName is the command a word names: its last path element, past
// zsh's = expansion, which runs a command by its path, in lower case, as
// macOS's file system finds it.
func commandName(lit string) string {
	return strings.ToLower(path.Base(strings.TrimPrefix(lit, "=")))
}

// runsCode reports whether the command name runs what the hook reads: a
// guarded tool, terrace, or a shell.
func runsCode(name string) bool { return guardedTools[name] || name == "terrace" || shells[name] }

// wrapped is the command the wrapper name runs from s, its words, and
// false where name runs none, or none the hook can tell, or the wrapper
// is read here whole.
func (r *reader) wrapped(name string, s statement, depth int) (statement, bool) {
	switch name {
	case "builtin":
		return s, true
	case "command":
		return afterOptions(s, "", nil)
	case "exec":
		return afterOptions(s, "a", nil)
	case "nohup":
		return afterOptions(s, "", nil)
	case "nice":
		return afterOptions(s, "n", []string{"adjustment"})
	case "time":
		return afterOptions(s, "o", []string{"output", "format"})
	case "timeout":
		after, ok := afterOptions(s, "sk", []string{"signal", "kill-after"})
		return after.from(1), ok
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
		r.parallel(s)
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
// variables it sets. A string -S splits is a command line of its own, read
// as a script.
func (r *reader) env(s statement, depth int) (statement, bool) {
	for i := 0; i < len(s.words); i++ {
		a := s.words[i]
		long, isLong := strings.CutPrefix(a.lit, "--")
		switch {
		case assignment.MatchString(a.head):
		case !a.option():
			return s.from(i), true
		case a.lit == "--":
			return s.from(i + 1), true
		case a.lit == "-":
		case isLong && strings.HasPrefix(long, "split-string"):
			if script, ok := optionValue(s.words, &i, strings.TrimPrefix(long, "split-string"), "="); ok {
				r.inline("env", script, s.in, depth)
			}
			return statement{}, false
		case isLong:
			if !strings.Contains(long, "=") && (long == "unset" || long == "chdir") {
				i++
			}
		default:
			j := valueAt(a.lit, "uCPS")
			if j < 0 {
				continue
			}
			value, ok := optionValue(s.words, &i, a.lit[j+1:], "")
			if a.lit[j] != 'S' {
				continue
			}
			if ok {
				r.inline("env", value, s.in, depth)
			}
			return statement{}, false
		}
	}
	return statement{}, false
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

// find reads each command find's -exec, -execdir, -ok and -okdir run,
// each up to its ; or +. The {} find puts a path in for may be any file.
func (r *reader) find(s statement, depth int) {
	ws := s.words
	for i := 0; i < len(ws); i++ {
		if !ws[i].named("-exec") && !ws[i].named("-execdir") && !ws[i].named("-ok") && !ws[i].named("-okdir") {
			continue
		}
		var command []word
		for i++; i < len(ws) && !ws[i].named(";") && !ws[i].named("+"); i++ {
			w := ws[i]
			if w.named("{}") {
				w = word{lit: "*", ok: true, glob: true, found: true, text: "*", head: "*"}
			}
			command = append(command, w)
		}
		r.run(statement{words: command, in: s.in}, depth)
	}
}

// parallel refuses a guarded tool, terrace or a shell that GNU parallel
// may run among its words, as the command or as an input it runs, each
// taking words of parallel's own.
func (r *reader) parallel(s statement) {
	for _, w := range s.words {
		for f := range strings.FieldsSeq(w.text) {
			if name := commandName(f); runsCode(name) {
				r.refuse(Unreadable{Reason: ReasonXargs, Command: name})
				return
			}
		}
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
