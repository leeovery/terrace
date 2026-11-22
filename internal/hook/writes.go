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
// rules and hook that guard it. restorable are those git tracks, which
// its restores write.
var (
	guardedFiles = []string{repo.ConfigFile, claudecode.SettingsFile, claudecode.LocalSettingsFile}
	restorable   = []string{repo.ConfigFile, claudecode.SettingsFile}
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
		r.operandTargets(args)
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
		r.operandTargets(args)
		r.operandsRemoved(args)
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
		r.operandTargets(args)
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
		r.operandTargets(args)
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

// removed notes the settings' folder, or a folder that holds terrace's
// root or one of the other settings files Claude Code reads, among words
// removed or moved away.
func (r *reader) removed(words []word) {
	for _, w := range words {
		switch {
		case w.found:
			if w.finds(settingsDir) {
				r.write(settingsDir)
			}
		case w.glob:
			if slices.ContainsFunc(r.here(), func(d string) bool {
				abs := r.joined(d, w.text)
				if abs == "" || r.at.Root == "" {
					return globByName(w.text, settingsDir)
				}
				return r.globReaches(abs, r.at.Root+"/"+settingsDir)
			}) {
				r.write(w.text)
			}
		case r.settingsFolder(w) || r.holdsGuarded(w):
			r.write(w.text)
		}
	}
}

func (r *reader) targets(words []word) {
	for _, w := range words {
		r.target(w)
	}
}

// checked is a word of a statement's a writer has read, as kind, in the
// folders of gen: a writer among the words after another's reads only
// what's left of the same words, so reads them as far as the first it
// has read before.
type checked struct {
	w    *word
	kind checkKind
	gen  int
}

type checkKind int

const (
	checkTarget checkKind = iota
	checkRemoved
	checkOperand
)

// operandTargets notes each operand of args, a statement's words from
// one on, a writer writes, as target does. An option is none: no guarded
// file's name begins with -.
func (r *reader) operandTargets(args []word) {
	for i := range args {
		a := &args[i]
		if !r.note(checked{a, checkTarget, r.gen}) {
			return
		}
		if !a.option() {
			r.target(*a)
		}
	}
}

// operandsRemoved notes each operand of args, a statement's words from one
// on, a command removes, as removed does.
func (r *reader) operandsRemoved(args []word) {
	for i := range args {
		a := &args[i]
		if !r.note(checked{a, checkRemoved, r.gen}) {
			return
		}
		if !a.option() {
			r.removed([]word{*a})
		}
	}
}

// target notes w, a word naming a file a command writes, where it may be
// a guarded file: as it's named, for a glob, each it may match, and for
// what find finds, each its tests may pass.
func (r *reader) target(w word) {
	switch {
	case w.found:
		for _, f := range slices.Concat(guardedFiles, r.at.Settings) {
			if w.finds(f) {
				r.write(f)
			}
		}
	case w.glob:
		r.writeAll(r.globMatches(w.text))
	case r.guarded(w):
		r.write(w.text)
	}
}

// operandWrites notes each operand of an unknown command that's exactly a
// guarded file's path. An option is none: no guarded file's name begins
// with -.
func (r *reader) operandWrites(args []word) {
	for i := range args {
		a := &args[i]
		if !r.note(checked{a, checkOperand, r.gen}) {
			return
		}
		if a.ok && !a.glob && !a.option() && r.guarded(*a) {
			r.write(a.lit)
		}
	}
}

func (r *reader) writeAll(files []string) {
	for _, f := range files {
		r.write(f)
	}
}
