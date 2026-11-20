package hook

import (
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/repo"
)

// The files whose writes the hook asks about (5.6.8), as paths from the
// repo's root: terrace.hcl, and Claude Code's settings, which hold the
// rules and hook that guard it, and the folder that holds them. restorable
// are those git tracks, which its restores write.
var (
	guardedFiles = []string{repo.ConfigFile, claudecode.SettingsFile, claudecode.LocalSettingsFile}
	restorable   = []string{repo.ConfigFile, claudecode.SettingsFile}
	settingsDir  = path.Dir(claudecode.SettingsFile)
)

// redirect notes a redirect that writes a guarded file. A duplication of
// a descriptor, as 2>&1, writes no file.
func (r *reader) redirect(rd *syntax.Redirect) {
	switch rd.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrInOut, syntax.RdrClob, syntax.AppClob,
		syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob:
	case syntax.DplOut:
		if t := readWord(rd.Word).text; t == "-" || strings.Trim(t, "0123456789") == "" {
			return
		}
	case syntax.RdrIn, syntax.DplIn, syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
		return
	}
	r.target(readWord(rd.Word))
}

// writer notes the guarded files the command name writes, args its words:
// editing in place, tee, copying, moving or linking onto one, removing
// one or the folder of the settings, and git restoring one. A command
// that only names one writes nothing.
func (r *reader) writer(name string, args []word) {
	switch name {
	case "sed":
		if slices.ContainsFunc(args, shortOption('i', "--in-place")) {
			r.targets(operands(args))
		}
	case "perl", "ruby":
		if slices.ContainsFunc(args, shortOption('i', "")) {
			r.targets(operands(args))
		}
	case "awk", "gawk":
		if slices.ContainsFunc(args, func(a word) bool { return strings.Contains(a.text, "inplace") }) {
			r.targets(operands(args))
		}
	case "tee", "truncate":
		r.targets(operands(args))
	case "cp", "ln", "install":
		r.copied(args)
	case "mv":
		sources := r.copied(args)
		r.targets(sources)
		r.removed(sources)
	case "rm", "unlink", "rmdir":
		r.targets(operands(args))
		r.removed(operands(args))
	case "dd":
		for _, a := range args {
			if file, ok := strings.CutPrefix(a.text, "of="); ok {
				r.target(word{lit: file, ok: a.ok, text: file})
			}
		}
	case "git":
		r.git(args)
	}
}

// shortOption is whether a word is the short option c, alone or in a
// cluster, or the long option long.
func shortOption(c byte, long string) func(word) bool {
	return func(a word) bool {
		if strings.HasPrefix(a.text, "--") {
			return long != "" && strings.HasPrefix(a.text, long)
		}
		return strings.HasPrefix(a.text, "-") && strings.IndexByte(a.text, c) > 0
	}
}

// operands are the words of args that aren't options, every word after --
// included.
func operands(args []word) []word {
	var out []word
	for i, a := range args {
		if a.named("--") {
			return append(out, args[i+1:]...)
		}
		if !a.option() {
			out = append(out, a)
		}
	}
	return out
}

// copied notes a copy, move or link onto a guarded file, and is what it
// copies from: onto its last operand, or the folder -t names; a folder
// takes each file by its own name.
func (r *reader) copied(args []word) []word {
	var dest *word
	var sources []word
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a.named("-t") && i+1 < len(args):
			i++
			folder := args[i]
			folder.text += "/"
			dest = &folder
		case a.ok && strings.HasPrefix(a.lit, "--target-directory="):
			folder := word{ok: true, text: strings.TrimPrefix(a.lit, "--target-directory=") + "/"}
			dest = &folder
		case a.named("--"):
			sources = append(sources, args[i+1:]...)
			i = len(args)
		case !a.option():
			sources = append(sources, a)
		}
	}
	if dest == nil && len(sources) > 0 {
		dest, sources = &sources[len(sources)-1], sources[:len(sources)-1]
	}
	if dest == nil {
		return nil
	}
	r.target(*dest)
	if folder(dest.text) {
		for _, s := range sources {
			if into := path.Join(dest.text, path.Base(s.text)); guarded(into) {
				r.write(into)
			}
		}
	}
	return sources
}

// folder reports whether text names a folder for certain, so a file
// copied or moved there takes its own name.
func folder(text string) bool {
	clean := path.Clean(text)
	return strings.HasSuffix(text, "/") || clean == "." || clean == ".." || path.Base(clean) == settingsDir
}

// removed notes the folder of the settings among words removed or moved
// away.
func (r *reader) removed(words []word) {
	for _, w := range words {
		clean := path.Clean(w.text)
		if w.text != "" && path.Base(clean) == settingsDir || w.glob && globElement(path.Base(clean), settingsDir) {
			r.write(w.text)
		}
	}
}

func (r *reader) targets(words []word) {
	for _, w := range words {
		r.target(w)
	}
}

// target notes w, a word naming a file a command writes, where it may be
// a guarded file: as it's named, or for a glob, each it may match.
func (r *reader) target(w word) {
	if w.found {
		r.writeAll(guardedFiles)
		return
	}
	if w.glob {
		for _, f := range guardedFiles {
			if globMatches(w.text, f) {
				r.write(f)
			}
		}
		return
	}
	if guarded(w.text) {
		r.write(w.text)
	}
}

// guarded reports whether text names a guarded file: terrace.hcl in any
// folder, or the settings of Claude Code's folder.
func guarded(text string) bool {
	if text == "" {
		return false
	}
	clean := path.Clean(text)
	if path.Base(clean) == repo.ConfigFile {
		return true
	}
	return slices.ContainsFunc(guardedFiles[1:], func(f string) bool {
		return clean == f || strings.HasSuffix(clean, "/"+f)
	})
}

// globMatches reports whether pattern, a glob, may match the guarded file
// f, a path from the root, element by element: from the folder the
// command runs in, or any above it, or from the top of the file system.
func globMatches(pattern, f string) bool {
	ps, fs := strings.Split(path.Clean(pattern), "/"), strings.Split(f, "/")
	for len(ps) > 1 && ps[0] == ".." {
		ps = ps[1:]
	}
	if ps[0] == "" && len(ps) > len(fs) {
		ps = ps[len(ps)-len(fs):]
	}
	if len(ps) != len(fs) {
		return false
	}
	for j := range ps {
		if !globElement(ps[j], fs[j]) {
			return false
		}
	}
	return true
}

// globElement reports whether a glob's element matches name, as a shell
// matches it: a name led by a dot only where the element is.
func globElement(element, name string) bool {
	if strings.HasPrefix(name, ".") && !strings.HasPrefix(element, ".") {
		return false
	}
	ok, err := path.Match(element, name)
	return ok || err != nil
}

// git notes what git's restores write: a checkout or restore of a guarded
// file or of the whole tree, a hard reset, a stash, and a switch of
// branch.
func (r *reader) git(args []word) {
	sub, rest := gitCommand(args)
	switch sub {
	case "checkout":
		r.checkout(rest)
	case "restore":
		r.pathspecs(operandsPast(rest, "s", []string{"source"}))
	case "reset":
		if slices.ContainsFunc(rest, func(a word) bool { return a.named("--hard") || a.named("--merge") || a.named("--keep") }) {
			r.restored()
		}
	case "stash":
		if ops := operands(rest); len(ops) == 0 || !slices.Contains([]string{"list", "show", "drop", "clear", "create", "store"}, ops[0].lit) {
			r.restored()
		}
	case "switch":
		if !creatingAtHead(rest, "cC", []string{"create", "force-create", "orphan"}) {
			r.restored()
		}
	}
}

// checkout notes what git checkout writes: the paths after --, or after
// the commit it names; or with none, the branch it switches to, but for
// one it makes where it stands.
func (r *reader) checkout(args []word) {
	if dd := slices.IndexFunc(args, func(a word) bool { return a.named("--") }); dd >= 0 && dd+1 < len(args) {
		r.pathspecs(args[dd+1:])
		return
	}
	if creatingAtHead(args, "bB", []string{"orphan"}) {
		return
	}
	ops := operandsPast(args, "bB", []string{"orphan"})
	switch {
	case len(ops) > 1:
		r.pathspecs(ops[1:])
	case len(ops) == 1 && !r.pathspecs(ops):
		r.restored()
	}
}

// creatingAtHead reports whether a git switch or checkout, args its words,
// makes a branch where HEAD stands, with an option of valued or long, so
// writes no file.
func creatingAtHead(args []word, valued string, long []string) bool {
	creates := slices.ContainsFunc(args, func(a word) bool {
		name, isLong := strings.CutPrefix(a.lit, "--")
		return a.ok && (isLong && slices.Contains(long, name) || !isLong && len(a.lit) == 2 && valueAt(a.lit, valued) == 1)
	})
	return creates && len(operandsPast(args, valued, long)) == 0
}

// operandsPast are the operands of args, the values of options of valued
// and long left out.
func operandsPast(args []word, valued string, long []string) []word {
	var out []word
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a.named("--"):
			return append(out, args[i+1:]...)
		case !a.option():
			out = append(out, a)
		case takesValue(a.lit, valued, long):
			i++
		}
	}
	return out
}

// pathspecs notes the guarded files git pathspecs reach, and reports
// whether they reach any: one named, the whole tree, or the settings'
// folder.
func (r *reader) pathspecs(specs []word) bool {
	before := len(r.writes)
	for _, p := range specs {
		text := strings.TrimPrefix(p.text, ":/")
		switch clean := path.Clean(text); {
		case clean == "." || strings.HasPrefix(p.text, ":") && text == p.text || allParents(clean):
			r.restored()
		case path.Base(clean) == settingsDir:
			r.write(p.text)
		default:
			r.target(word{text: text, glob: p.glob})
		}
	}
	return len(r.writes) > before
}

// allParents reports whether clean, a cleaned path, climbs folders alone.
func allParents(clean string) bool {
	return !slices.ContainsFunc(strings.Split(clean, "/"), func(e string) bool { return e != ".." })
}

// restored notes the guarded files git tracks, which a restore of the
// whole tree writes.
func (r *reader) restored() { r.writeAll(restorable) }

func (r *reader) writeAll(files []string) {
	for _, f := range files {
		r.write(f)
	}
}

// gitCommand is the git command args run, and its words, past git's own
// options: -C, -c and the long ones that take a value take the word after
// them.
func gitCommand(args []word) (string, []word) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case !strings.HasPrefix(a.text, "-"):
			return a.text, args[i+1:]
		case takesValue(a.text, "Cc", []string{"git-dir", "work-tree", "namespace", "super-prefix", "config-env"}):
			i++
		}
	}
	return "", nil
}
