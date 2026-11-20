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

// writer notes the guarded files the command name writes, args its words,
// and reports whether it's a writer the hook knows: editing in place, tee
// and the like, copying, moving or linking onto one or a folder onto the
// settings' folder, removing one or that folder, patching, and git's
// restores and removals. A command that only names one writes nothing.
func (r *reader) writer(name string, args []word) bool {
	switch name {
	case "sed", "gsed":
		r.inPlace(args, sedInPlace)
	case "perl", "ruby":
		r.inPlace(args, perlInPlace)
	case "awk", "gawk":
		r.inPlace(args, func(a word) bool { return strings.Contains(a.text, "inplace") })
	case "yq":
		r.inPlace(args, func(a word) bool { return a.named("-i") || strings.HasPrefix(a.text, "--inplace") })
	case "tee", "sponge":
		r.targets(operands(args))
	case "truncate":
		r.targets(operandsPast(args, "sr", []string{"size", "reference"}))
	case "sd":
		if ops := operandsPast(args, "nf", []string{"max-replacements", "flags"}); len(ops) > 2 {
			r.targets(ops[2:])
		}
	case "patch":
		r.patched(args)
	case "sort":
		r.optionTargets(args, "o", "--output")
	case "cp", "ln", "install", "rsync", "ditto":
		r.copied(name, args)
	case "mv":
		sources := r.copied(name, args)
		r.targets(sources)
		r.removed(sources)
	case "rm", "unlink", "rmdir", "trash":
		r.targets(operands(args))
		r.removed(operands(args))
	case "dd":
		for _, a := range args {
			if file, ok := strings.CutPrefix(a.text, "of="); ok {
				r.target(word{lit: file, ok: a.ok, text: file})
			}
		}
	case "ex", "vi", "vim", "nvim":
		if !slices.ContainsFunc(args, scripted) {
			return false
		}
		r.targets(operands(args))
	case "git":
		r.git(args)
	default:
		return false
	}
	return true
}

// inPlace notes the operands of a command that edits files in place,
// where an option of args says it does.
func (r *reader) inPlace(args []word, edits func(word) bool) {
	if slices.ContainsFunc(args, edits) {
		r.targets(operands(args))
	}
}

// sedInPlace is whether a is sed's -i, alone or in a cluster before an
// option that takes the rest of the word, or --in-place.
func sedInPlace(a word) bool {
	if strings.HasPrefix(a.text, "--") {
		return strings.HasPrefix(a.text, "--in-place")
	}
	return clusterHas(a.text, 'i', "ef")
}

// perlInPlace is whether a is perl's or ruby's -i, in a cluster of
// switches before one that takes the rest of the word, as -M does.
func perlInPlace(a word) bool { return clusterHas(a.text, 'i', "MmIdxlCeE0") }

// clusterHas reports whether opt, a cluster of short options, holds c
// before any option of rest, each of which takes the rest of the word.
func clusterHas(opt string, c byte, rest string) bool {
	if !strings.HasPrefix(opt, "-") || strings.HasPrefix(opt, "--") {
		return false
	}
	for j := 1; j < len(opt); j++ {
		switch {
		case opt[j] == c:
			return true
		case strings.IndexByte(rest, opt[j]) >= 0:
			return false
		}
	}
	return false
}

// scripted is whether a is an option that has ex or vim run commands of
// its own, so write without a person.
func scripted(a word) bool {
	return a.named("-c") || a.named("-s") || a.named("-e") || a.named("-E") || a.named("-es") || a.ok && strings.HasPrefix(a.lit, "+")
}

// patched notes what patch writes: the file -o names, or the file it
// names, or with neither, any file the patch names.
func (r *reader) patched(args []word) {
	if r.optionTargets(args, "o", "--output") {
		return
	}
	if ops := operandsPast(args, "ipdDBrVYzF", []string{"input", "directory", "prefix", "suffix", "reject-file", "strip"}); len(ops) > 0 {
		r.target(ops[0])
		return
	}
	r.target(anyFile)
}

// optionTargets notes the file the option -short or long names among
// args, and reports whether it names one.
func (r *reader) optionTargets(args []word, short, long string) bool {
	for i := 0; i < len(args); i++ {
		a := args[i]
		value, given := strings.CutPrefix(a.text, long+"=")
		if !given && (a.named("-"+short) || a.named(long)) && i+1 < len(args) {
			i++
			r.target(args[i])
			return true
		}
		if !given {
			value, given = strings.CutPrefix(a.text, "-"+short)
			given = given && value != "" && !strings.HasPrefix(a.text, "--")
		}
		if given {
			r.target(word{lit: value, ok: a.ok, text: value})
			return true
		}
	}
	return false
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

// copied notes a copy, move or link onto a guarded file, or of a folder
// onto the settings' folder, and is what it copies from: onto its last
// operand, or the folder -t names; a folder takes each file by its own
// name. A move or ditto copies folders, as does a copy whose option says
// so.
func (r *reader) copied(name string, args []word) []word {
	var dest *word
	var sources []word
	recursive := name == "mv" || name == "ditto"
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a.named("-t") && i+1 < len(args):
			i++
			dest = folderWord(args[i].text, args[i].ok)
		case a.ok && strings.HasPrefix(a.lit, "--target-directory="):
			dest = folderWord(strings.TrimPrefix(a.lit, "--target-directory="), true)
		case a.ok && strings.HasPrefix(a.lit, "-t") && !strings.HasPrefix(a.lit, "--"):
			dest = folderWord(strings.TrimPrefix(a.lit, "-t"), true)
		case a.named("--"):
			sources = append(sources, args[i+1:]...)
			i = len(args)
		case !a.option():
			sources = append(sources, a)
		default:
			recursive = recursive || a.named("--recursive") || a.named("--archive") || clusterHas(a.text, 'r', "") ||
				clusterHas(a.text, 'R', "") || clusterHas(a.text, 'a', "")
		}
	}
	if dest == nil && len(sources) > 0 {
		dest, sources = &sources[len(sources)-1], sources[:len(sources)-1]
	}
	if dest == nil {
		return nil
	}
	r.target(*dest)
	if recursive && r.settingsFolder(*dest) {
		r.write(dest.text)
		return sources
	}
	if folder(dest.text) || r.settingsFolder(*dest) {
		for _, s := range sources {
			into := path.Join(dest.text, path.Base(s.text))
			if w := (word{lit: into, ok: dest.ok && s.ok, text: into}); r.guarded(w) || r.settingsFolder(w) {
				r.write(into)
			}
		}
	}
	return sources
}

func folderWord(text string, ok bool) *word {
	return &word{lit: text + "/", ok: ok, text: text + "/"}
}

// folder reports whether text names a folder for certain, so a file
// copied or moved there takes its own name.
func folder(text string) bool {
	clean := path.Clean(text)
	return strings.HasSuffix(text, "/") || clean == "." || clean == ".."
}

// removed notes the settings' folder, or a folder that holds it, among
// words removed or moved away.
func (r *reader) removed(words []word) {
	for _, w := range words {
		switch {
		case w.found:
			if w.finds(settingsDir) {
				r.write(settingsDir)
			}
		case w.glob:
			if r.globReaches(w.text, settingsDir) {
				r.write(w.text)
			}
		case r.settingsFolder(w) || r.holdsRoot(w):
			r.write(w.text)
		}
	}
}

// holdsRoot reports whether w names terrace's root or a folder above it,
// resolved where the hook can, and else for certain only where it climbs
// folders alone.
func (r *reader) holdsRoot(w word) bool {
	if abs, ok := r.absolute(w); ok && r.at.Root != "" {
		return strings.EqualFold(abs, r.at.Root) || hasFoldedPrefix(r.at.Root, abs+"/")
	}
	clean := path.Clean(w.text)
	return w.text != "" && (clean == "." || allParents(clean))
}

// abs is text, a path, made absolute from the folder the line runs in.
func (r *reader) abs(text string) string {
	if path.IsAbs(text) {
		return path.Clean(text)
	}
	return path.Join(r.at.Cwd, text)
}

func (r *reader) targets(words []word) {
	for _, w := range words {
		r.target(w)
	}
}

// target notes w, a word naming a file a command writes, where it may be
// a guarded file: as it's named, for a glob, each it may match, and for
// what find finds, each its tests may pass.
func (r *reader) target(w word) {
	switch {
	case w.found:
		for _, f := range guardedFiles {
			if w.finds(f) {
				r.write(f)
			}
		}
	case w.glob:
		for _, f := range guardedFiles {
			if r.globReaches(w.text, f) {
				r.write(f)
			}
		}
	case r.guarded(w):
		r.write(w.text)
	}
}

// operandWrites notes each operand of an unknown command that's exactly a
// guarded file's path.
func (r *reader) operandWrites(args []word) {
	for _, a := range operands(args) {
		if a.ok && !a.glob && r.guarded(a) {
			r.write(a.lit)
		}
	}
}

// placed reports whether the hook knows the folder the line's paths are
// read from: it knows where the line runs, and the line hasn't moved from
// there, nor does the command run in a folder of its own.
func (r *reader) placed() bool { return r.at.Cwd != "" && !r.moved && r.ownFolder == 0 }

// absolute is w, a literal path, made absolute, where the hook is placed
// and w names no home folder.
func (r *reader) absolute(w word) (string, bool) {
	if !w.ok || !r.placed() || w.text == "" || strings.HasPrefix(w.text, "~") {
		return "", false
	}
	return r.abs(w.text), true
}

// resolved is w, a literal path, as a path from terrace's root, "." for the
// root itself; false where the hook can't resolve it, or it leads outside
// the root, which may be the root by another of its names. macOS's file
// system folds case.
func (r *reader) resolved(w word) (string, bool) {
	abs, ok := r.absolute(w)
	root := r.at.Root
	switch {
	case !ok || root == "":
		return "", false
	case strings.EqualFold(abs, root):
		return ".", true
	case hasFoldedPrefix(abs, root+"/"):
		return abs[len(root)+1:], true
	}
	return "", false
}

// hasFoldedPrefix reports whether s begins with prefix, case folded.
func hasFoldedPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// hasFoldedSuffix reports whether s ends with suffix, case folded.
func hasFoldedSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix)
}

// watched reports whether w names, by its full path, one of the other
// settings files Claude Code reads where the line runs.
func (r *reader) watched(w word) bool {
	abs, ok := r.absolute(w)
	return ok && slices.ContainsFunc(r.at.Settings, func(f string) bool { return strings.EqualFold(f, abs) })
}

// guarded reports whether w names a guarded file: one of the other
// settings files Claude Code reads, or resolved against the folder the
// line runs in, where the hook can, and else by its name: terrace.hcl in
// any folder, or the settings of a folder named as Claude Code's.
func (r *reader) guarded(w word) bool {
	if r.watched(w) {
		return true
	}
	if rel, ok := r.resolved(w); ok {
		return slices.ContainsFunc(guardedFiles, func(f string) bool { return strings.EqualFold(f, rel) })
	}
	if w.text == "" {
		return false
	}
	clean := path.Clean(w.text)
	if strings.EqualFold(path.Base(clean), repo.ConfigFile) {
		return true
	}
	return slices.ContainsFunc(guardedFiles[1:], func(f string) bool {
		return strings.EqualFold(clean, f) || hasFoldedSuffix(clean, "/"+f)
	})
}

// settingsFolder reports whether w names the settings' folder, as guarded
// tells a guarded file.
func (r *reader) settingsFolder(w word) bool {
	if rel, ok := r.resolved(w); ok {
		return strings.EqualFold(rel, settingsDir)
	}
	return w.text != "" && strings.EqualFold(path.Base(path.Clean(w.text)), settingsDir)
}

// globReaches reports whether pattern, a glob, may match f, a path from the
// root: resolved against the folder the line runs in, where the hook can
// and the folders the glob names before its first pattern lead to the root
// or within it, and else from it or any folder above it.
func (r *reader) globReaches(pattern, f string) bool {
	if r.placed() && r.at.Root != "" {
		ps := strings.Split(strings.ToLower(r.abs(pattern)), "/")
		fixed := ps
		if i := slices.IndexFunc(ps, isPattern); i >= 0 {
			fixed = ps[:i]
		}
		prefix := strings.Join(fixed, "/")
		root := strings.ToLower(r.at.Root)
		if prefix == root || strings.HasPrefix(prefix, root+"/") || strings.HasPrefix(root, prefix+"/") {
			return globPath(ps, strings.Split(root+"/"+strings.ToLower(f), "/"))
		}
	}
	ps, fs := strings.Split(path.Clean(pattern), "/"), strings.Split(f, "/")
	for len(ps) > 1 && ps[0] == ".." {
		ps = ps[1:]
	}
	if ps[0] == "" && len(ps) > len(fs) {
		ps = ps[len(ps)-len(fs):]
	}
	return globPath(ps, fs)
}

// globPath reports whether the glob's elements ps match the path's fs, a
// ** matching any elements, none included, that a dot doesn't lead.
func globPath(ps, fs []string) bool {
	if len(ps) == 0 {
		return len(fs) == 0
	}
	if ps[0] == "**" {
		for k := 0; k <= len(fs); k++ {
			if globPath(ps[1:], fs[k:]) {
				return true
			}
			if k < len(fs) && strings.HasPrefix(fs[k], ".") {
				return false
			}
		}
		return false
	}
	return len(fs) > 0 && globElement(ps[0], fs[0]) && globPath(ps[1:], fs[1:])
}

// globElement reports whether a glob's element matches name, as a shell
// matches it: a name led by a dot only where the element is, and [!…] as
// a set it excludes.
func globElement(element, name string) bool {
	if strings.HasPrefix(name, ".") && !strings.HasPrefix(element, ".") {
		return false
	}
	ok, err := path.Match(strings.ReplaceAll(element, "[!", "[^"), name)
	return ok || err != nil
}

func (r *reader) writeAll(files []string) {
	for _, f := range files {
		r.write(f)
	}
}

// isPattern reports whether a path element is a pattern, not a name.
func isPattern(element string) bool { return strings.ContainsAny(element, "*?[") }
