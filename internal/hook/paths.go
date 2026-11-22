package hook

import (
	"path"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/repo"
)

// maxFolders is how many folders the line may be in that the hook follows,
// past which it reads the line as in a folder it can't tell.
const maxFolders = 32

// here are the folders the command being read may run in.
func (r *reader) here() []string {
	if r.cmd != nil {
		return r.cmd
	}
	return r.line
}

// joined is the path text names from the folder d: empty where it names
// another person's home folder, or is relative and d computed.
func (r *reader) joined(d, text string) string {
	switch {
	case text == "~" || strings.HasPrefix(text, "~/"):
		if r.at.Home == "" {
			return ""
		}
		return path.Join(r.at.Home, text[1:])
	case strings.HasPrefix(text, "~"):
		return ""
	case path.IsAbs(text):
		return path.Clean(text)
	case d == "":
		return ""
	}
	return path.Join(d, text)
}

// folderOf is the folder w names from d, empty where it can't be told.
func (r *reader) folderOf(d string, w word) string {
	if !w.ok || w.glob {
		return ""
	}
	return r.joined(d, w.lit)
}

// move notes where cd or pushd may take the line, its words args. A move
// may fail, leaving the line where it was, so the folders before stay; popd
// and pushd with no folder return to a folder the line was in, and cd -,
// to one it may not have been in.
func (r *reader) move(name string, args []word) {
	ops := operands(args)
	var to []string
	switch {
	case name == "popd":
		return
	case slices.ContainsFunc(args, func(a word) bool { return a.named("-") }):
		to = []string{""}
	case len(ops) == 0 && name == "cd":
		to = []string{r.joined("", "~")}
	case len(ops) == 0:
		return
	default:
		for _, d := range r.here() {
			to = append(to, r.folderOf(d, ops[0]))
		}
	}
	r.line = withFolders(r.line, to)
	if r.cmd != nil {
		r.cmd = withFolders(r.cmd, to)
	}
	r.gen++
}

// withFolders is folders with each of to added, or the one folder that
// can't be told where they grow past maxFolders.
func withFolders(folders, to []string) []string {
	out := slices.Clone(folders)
	for _, d := range to {
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	if len(out) > maxFolders {
		return []string{""}
	}
	return out
}

// runIn notes the folders the command runs in, named by words, each from
// the one before, as git -C a -C b runs in a/b.
func (r *reader) runIn(words []word) {
	folders := r.here()
	for _, w := range words {
		next := make([]string, 0, len(folders))
		for _, d := range folders {
			next = withFolders(next, []string{r.folderOf(d, w)})
		}
		folders = next
	}
	r.cmd = folders
	r.gen++
}

// folderOptions are the options of a command that runs in a folder its
// words name: the short and long option naming it, the short and long
// options that take a value, and the long options that set where it runs
// in a way the hook can't follow, as git's --work-tree.
type folderOptions struct {
	short      byte
	long       string
	valued     string
	longValued []string
	elsewhere  []string
}

var folderOptionsOf = map[string]folderOptions{
	"git": {short: 'C', valued: "Cc", longValued: []string{"git-dir", "work-tree", "namespace", "super-prefix", "config-env", "exec-path"},
		elsewhere: []string{"git-dir", "work-tree"}},
	"env": {short: 'C', long: "chdir", valued: "uCPS", longValued: []string{"unset", "chdir", "split-string"}},
	"sudo": {short: 'D', long: "chdir", valued: "ugCDhpRrtTU",
		longValued: []string{"user", "group", "close-from", "chdir", "host", "prompt", "chroot", "role", "type", "command-timeout", "other-user"}},
	"mise": {short: 'C', long: "cd", valued: "CEj", longValued: []string{"cd", "env", "jobs"}},
}

// ownFolder is the words naming the folder the command name runs in, as
// git -C, env -C, sudo -D and mise -C do among the options before its
// command, a computed word for a folder the hook can't follow; false
// where it names none.
func ownFolder(name string, args []word) ([]word, bool) {
	o, ok := folderOptionsOf[name]
	if !ok {
		return nil, false
	}
	var folders []word
	for i := 0; i < len(args); i++ {
		a := args[i]
		if name != "git" && assignment.MatchString(a.head) {
			continue
		}
		if !a.option() || a.lit == "--" {
			break
		}
		if long, isLong := strings.CutPrefix(a.lit, "--"); isLong {
			n, v, given := strings.Cut(long, "=")
			value := word{lit: v, ok: true, text: v, head: v, tail: v}
			if !given && slices.Contains(o.longValued, n) && i+1 < len(args) {
				i++
				value = args[i]
			}
			switch {
			case slices.Contains(o.elsewhere, n):
				folders = append(folders, word{})
			case n == o.long && o.long != "":
				folders = append(folders, value)
			}
			continue
		}
		j := valueAt(a.lit, o.valued)
		if j < 0 {
			continue
		}
		value, _ := optionValue(args, &i, a.lit[j+1:], "")
		if a.lit[j] == o.short {
			folders = append(folders, value)
		}
	}
	return folders, len(folders) > 0
}

// real is abs as the file system resolves it.
func (r *reader) real(abs string) string {
	if r.at.Resolve == nil {
		return abs
	}
	if real, ok := r.realOf[abs]; ok {
		return real
	}
	if r.realOf == nil {
		r.realOf = map[string]string{}
	}
	real := r.at.Resolve(abs)
	r.realOf[abs] = real
	return real
}

// within reports whether p is the folder dir or within it, case folded,
// as macOS's file system finds it.
func within(p, dir string) bool {
	return strings.EqualFold(p, dir) || hasFoldedPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// fromRoot is abs, an absolute path, as a path from terrace's root as the
// file system resolves it, "." for the root itself; false where it leads
// outside the root.
func (r *reader) fromRoot(abs string) (string, bool) {
	real := r.real(abs)
	switch root := r.at.Root; {
	case strings.EqualFold(real, root):
		return ".", true
	case within(real, root):
		return real[len(root)+1:], true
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

// watched is the one of the other settings files Claude Code reads that
// abs names, as written or as the file system resolves it; empty where
// it names none.
func (r *reader) watched(abs string) string {
	real := r.real(abs)
	for _, f := range r.at.Settings {
		if strings.EqualFold(f, abs) || strings.EqualFold(f, real) {
			return f
		}
	}
	return ""
}

// guarded reports whether w names a guarded file from any folder the
// command may run in: one of the other settings files Claude Code reads,
// or a guarded file of terrace's root, resolved where the hook can. A
// path it can't resolve is told by its name: terrace.hcl in any folder,
// or the settings of a folder named as Claude Code's, and the settings'
// names alone where the folder is computed. A path that leads outside the
// root is no guarded file of it. A word an expansion leads is told by its
// tail.
func (r *reader) guarded(w word) bool {
	if !w.ok {
		return r.byTail(w) || byName(w.text, false)
	}
	return slices.ContainsFunc(r.here(), func(d string) bool { return r.guardedFrom(d, w.text) })
}

func (r *reader) guardedFrom(d, text string) bool {
	abs := r.joined(d, text)
	switch {
	case text == "":
		return false
	case abs == "":
		return byName(text, true)
	case r.watched(abs) != "":
		return true
	case r.at.Root == "":
		return byName(text, false)
	}
	rel, ok := r.fromRoot(abs)
	return ok && slices.ContainsFunc(guardedFiles, func(f string) bool { return strings.EqualFold(f, rel) })
}

// byName reports whether text, a path, names a guarded file by its name:
// terrace.hcl in any folder, or the settings of a folder named as Claude
// Code's, and with bare, a settings file's name alone too.
func byName(text string, bare bool) bool {
	if text == "" {
		return false
	}
	clean := path.Clean(text)
	if strings.EqualFold(path.Base(clean), repo.ConfigFile) {
		return true
	}
	return slices.ContainsFunc(guardedFiles[1:], func(f string) bool {
		return strings.EqualFold(clean, f) || hasFoldedSuffix(clean, "/"+f) || bare && strings.EqualFold(clean, path.Base(f))
	})
}

// Guarded reports whether p, a path from the top of a work tree, names a
// guarded file by its name.
func Guarded(p string) bool { return byName(p, false) }

// guardedPaths are the guarded files as full a path as the hook knows:
// the other settings files Claude Code reads, and the root's own, from
// the root where there's one.
func (r *reader) guardedPaths() []string {
	paths := slices.Clone(r.at.Settings)
	for _, f := range guardedFiles {
		if r.at.Root != "" {
			f = r.at.Root + "/" + f
		}
		paths = append(paths, f)
	}
	return paths
}

// byTail reports whether w, a word an expansion leads, may name a guarded
// file by its tail, the literal text after its last expansion. The
// expansion may end in any folder, so the tail's whole elements are
// matched against the last of a guarded file's two, and its first, which
// the expansion may begin, against the end of the element it falls in.
func (r *reader) byTail(w word) bool {
	if w.head != "" || w.tail == "" {
		return false
	}
	return slices.ContainsFunc(r.guardedPaths(), func(f string) bool { return tailMatches(w.tail, f) })
}

func tailMatches(tail, file string) bool {
	ts, fs := strings.Split(tail, "/"), strings.Split(file, "/")
	if len(fs) > 2 {
		fs = fs[len(fs)-2:]
	}
	for i := 1; i <= len(ts) && i <= len(fs); i++ {
		t, f := ts[len(ts)-i], fs[len(fs)-i]
		if i == len(ts) {
			return hasFoldedSuffix(f, t)
		}
		if !strings.EqualFold(t, f) {
			return false
		}
	}
	return true
}

// settingsFolder reports whether w names the root's settings folder from
// any folder the command may run in, as guarded tells a guarded file.
func (r *reader) settingsFolder(w word) bool {
	byFolderName := w.text != "" && strings.EqualFold(path.Base(path.Clean(w.text)), settingsDir)
	if !w.ok {
		return byFolderName
	}
	return slices.ContainsFunc(r.here(), func(d string) bool {
		abs := r.joined(d, w.text)
		if abs == "" || r.at.Root == "" {
			return byFolderName
		}
		rel, ok := r.fromRoot(abs)
		return ok && strings.EqualFold(rel, settingsDir)
	})
}

// holdsGuarded reports whether w names a folder that holds terrace's root
// or one of the other settings files Claude Code reads, resolved where the
// hook can, and else for certain only where it climbs folders alone.
func (r *reader) holdsGuarded(w word) bool {
	clean := path.Clean(w.text)
	climbs := w.text != "" && (clean == "." || allParents(clean))
	if !w.ok {
		return false
	}
	return slices.ContainsFunc(r.here(), func(d string) bool {
		abs := r.joined(d, w.text)
		if abs == "" {
			return climbs
		}
		real := r.real(abs)
		holds := func(f string) bool { return f != "" && (within(f, abs) || within(f, real)) }
		return holds(r.at.Root) || slices.ContainsFunc(r.at.Settings, holds) || r.at.Root == "" && climbs
	})
}

// globMatches returns the guarded files pattern, a glob, may match from
// any folder the command may run in: each resolved against that folder,
// its fixed folders as the file system resolves them, where the hook can,
// and else by name, from the root or any folder above it.
func (r *reader) globMatches(pattern string) []string {
	var out []string
	for _, d := range r.here() {
		abs := r.joined(d, pattern)
		for _, f := range guardedFiles {
			full := ""
			if r.at.Root != "" {
				full = r.at.Root + "/" + f
			}
			if abs != "" && full != "" && r.globReaches(abs, full) || (abs == "" || full == "") && globByName(pattern, f) {
				out = append(out, f)
			}
		}
		for _, f := range r.at.Settings {
			if abs != "" && r.globReaches(abs, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// globReaches reports whether abs, an absolute glob, may match the file
// full: its folders before its first pattern resolved as the file system
// resolves them, case folded.
func (r *reader) globReaches(abs, full string) bool {
	ps := strings.Split(abs, "/")
	i := slices.IndexFunc(ps, isPattern)
	if i < 0 {
		i = len(ps)
	}
	prefix := strings.Join(ps[:i], "/")
	if prefix == "" {
		prefix = "/"
	}
	resolved := strings.Split(strings.TrimSuffix(r.real(prefix), "/"), "/")
	return globPath(lower(slices.Concat(resolved, ps[i:])), lower(strings.Split(r.real(path.Dir(full))+"/"+path.Base(full), "/")))
}

func lower(elements []string) []string {
	out := make([]string, len(elements))
	for i, e := range elements {
		out[i] = strings.ToLower(e)
	}
	return out
}

// globByName reports whether pattern, a glob, may match f, a path from the
// root, from the root or any folder above it.
func globByName(pattern, f string) bool {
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

// isPattern reports whether a path element is a pattern, not a name.
func isPattern(element string) bool { return strings.ContainsAny(element, "*?[") }

// allParents reports whether clean, a cleaned path, climbs folders alone.
func allParents(clean string) bool {
	return !slices.ContainsFunc(strings.Split(clean, "/"), func(e string) bool { return e != ".." })
}

// settingsDir is the folder of the root's settings files.
var settingsDir = path.Dir(claudecode.SettingsFile)
