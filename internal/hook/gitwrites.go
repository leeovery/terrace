package hook

import (
	"path"
	"slices"
	"strings"
)

// git notes what git writes of the work tree: a checkout or restore of a
// guarded file or of a folder that holds one, a forced checkout, a hard
// reset, a stash, a switch of branch, the plumbing that checks the index
// out, and git rm and mv but of the index alone.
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
	case "checkout-index":
		if slices.ContainsFunc(rest, func(a word) bool { return a.named("-a") || a.named("--all") || a.named("--stdin") }) {
			r.restored()
		} else {
			r.pathspecs(operandsPast(rest, "", []string{"prefix", "stage"}))
		}
	case "read-tree":
		if slices.ContainsFunc(rest, func(a word) bool { return a.named("-u") }) {
			r.restored()
		}
	case "rm", "mv":
		if slices.ContainsFunc(rest, func(a word) bool { return a.named("--cached") }) {
			return
		}
		r.writer(sub, rest)
	}
}

// checkout notes what git checkout writes: the paths after --, or after
// the commit it names; or with none, the branch it switches to, but for
// one it makes where it stands, and with -f, the whole tree.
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
	case len(ops) == 0 && slices.ContainsFunc(args, func(a word) bool { return a.named("-f") || a.named("--force") }):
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

// pathspecs notes the guarded files git pathspecs reach, and reports
// whether they reach any: a file, or a folder that holds one, resolved
// from the folder the line runs in where the hook can; the whole tree for
// a magic pathspec or a glob, which git matches itself.
func (r *reader) pathspecs(specs []word) bool {
	before := len(r.writes)
	for _, p := range specs {
		r.pathspec(p)
	}
	return len(r.writes) > before
}

func (r *reader) pathspec(p word) {
	text, top := strings.CutPrefix(p.text, ":/")
	switch {
	case strings.HasPrefix(p.text, ":") && !top, p.ok && strings.ContainsAny(text, "*?["):
		r.restored()
		return
	case top && text == "":
		r.restored()
		return
	case top && r.at.Root != "":
		text = path.Join(r.at.Root, text)
	}
	if _, ok := r.rootPath(text); ok && p.ok {
		abs := r.abs(text)
		for _, f := range restorable {
			if full := r.at.Root + "/" + f; full == abs || strings.HasPrefix(full, abs+"/") {
				r.write(f)
			}
		}
		return
	}
	switch clean := path.Clean(text); {
	case clean == "." || allParents(clean):
		r.restored()
	case path.Base(clean) == settingsDir:
		r.write(p.text)
	default:
		r.target(word{lit: text, ok: p.ok, text: text, glob: p.glob})
	}
}

// allParents reports whether clean, a cleaned path, climbs folders alone.
func allParents(clean string) bool {
	return !slices.ContainsFunc(strings.Split(clean, "/"), func(e string) bool { return e != ".." })
}

// restored notes the guarded files git tracks, which a restore of the
// whole tree writes.
func (r *reader) restored() { r.writeAll(restorable) }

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
