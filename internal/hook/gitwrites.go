package hook

import (
	"path"
	"slices"
	"strings"
)

// git notes what git writes of the work tree: a checkout or restore of a
// guarded file or of a folder that holds one, a move of the work tree to
// another commit, as a switch of branch, a hard reset or a stash does,
// which git tells; the plumbing that checks the index out, a patch, which
// may write any file, and
// git rm and mv but of the index alone.
func (r *reader) git(args []word) {
	sub, rest := gitCommand(args)
	switch sub {
	case "checkout":
		r.checkout(rest)
	case "switch":
		r.switched(rest)
	case "restore":
		r.pathspecs(operandsPast(rest, "s", []string{"source"}))
	case "reset":
		r.reset(rest)
	case "stash":
		r.stash(rest)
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
	case "apply":
		if !slices.ContainsFunc(rest, func(a word) bool {
			return a.named("--check") || a.named("--stat") || a.named("--numstat") || a.named("--summary") || a.named("--cached")
		}) {
			r.target(anyFile)
		}
	case "rm", "mv":
		if slices.ContainsFunc(rest, func(a word) bool { return a.named("--cached") }) {
			return
		}
		r.writer(sub, rest)
	}
}

// previous is the commit git's - names: the branch checked out before.
var previous = word{lit: "@{-1}", ok: true, text: "@{-1}"}

// checkout notes what git checkout writes: the paths after --, or after
// the commit it names; or with none, the work tree moved to the branch it
// switches to, - the one before, but for one it makes where it stands; and
// with -f, the changes it discards.
func (r *reader) checkout(args []word) {
	if dd := slices.IndexFunc(args, func(a word) bool { return a.named("--") }); dd >= 0 && dd+1 < len(args) {
		r.pathspecs(args[dd+1:])
		return
	}
	ops := operandsPast(args, "bB", []string{"orphan"})
	if slices.ContainsFunc(args, func(a word) bool { return a.named("-") }) {
		ops = append([]word{previous}, ops...)
	}
	switch {
	case len(ops) > 1:
		r.pathspecs(ops[1:])
	case len(ops) == 1 && !r.pathspecs(ops):
		r.movedTo(ops[0])
	}
	if slices.ContainsFunc(args, func(a word) bool { return a.named("-f") || a.named("--force") }) {
		r.discarded()
	}
}

// switched notes what git switch writes: the work tree moved to the
// branch or start point it names, - the one before, none for a branch it
// makes where it stands, the whole tree for an orphan, which starts
// empty, and the changes it discards.
func (r *reader) switched(args []word) {
	if slices.ContainsFunc(args, func(a word) bool { return a.named("--orphan") }) {
		r.restored()
		return
	}
	ops := operandsPast(args, "cC", []string{"create", "force-create"})
	if slices.ContainsFunc(args, func(a word) bool { return a.named("-") }) {
		ops = append([]word{previous}, ops...)
	}
	if len(ops) > 0 {
		r.movedTo(ops[0])
	}
	if slices.ContainsFunc(args, func(a word) bool { return a.named("-f") || a.named("--force") || a.named("--discard-changes") }) {
		r.discarded()
	}
}

// reset notes what a hard, merge or keep reset writes: the work tree moved
// to the commit it names, and the changes it discards.
func (r *reader) reset(args []word) {
	if !slices.ContainsFunc(args, func(a word) bool { return a.named("--hard") || a.named("--merge") || a.named("--keep") }) {
		return
	}
	if ops := operandsPast(args, "", nil); len(ops) > 0 {
		r.movedTo(ops[0])
	}
	r.discarded()
}

// stash notes what git stash writes: a push takes the work tree's changes
// away, an apply or pop puts a stash's back, and a branch checks out the
// commit the stash was made at, then puts it back.
func (r *reader) stash(args []word) {
	ops := operands(args)
	sub := "push"
	if len(ops) > 0 {
		sub = ops[0].lit
	}
	nth := func(i int) word {
		if i < len(ops) {
			return ops[i]
		}
		return word{lit: "stash@{0}", ok: true, text: "stash@{0}"}
	}
	switch sub {
	case "list", "show", "drop", "clear", "create", "store":
	case "apply", "pop":
		r.applied(nth(1))
	case "branch":
		s := nth(2)
		r.askGit(GitQuestion{From: "HEAD", To: s.lit + "^1"}, s)
		r.applied(s)
	default:
		r.discarded()
	}
}

// movedTo notes the work tree moved from HEAD to the commit target names,
// which writes what differs between them, and may carry or discard the
// work tree's own changes.
func (r *reader) movedTo(target word) {
	if !target.named("HEAD") && !target.named("@") {
		r.askGit(GitQuestion{From: "HEAD", To: target.lit}, target)
	}
	r.discarded()
}

// discarded notes the work tree's changes discarded.
func (r *reader) discarded() {
	r.askGit(GitQuestion{From: "HEAD"}, word{ok: true})
}

// applied notes the stash s names put back on the work tree.
func (r *reader) applied(s word) {
	r.askGit(GitQuestion{From: s.lit + "^1", To: s.lit}, s)
}

// askGit asks git q about the guarded files, where the hook can place the
// line and git's words, by, are literal; else it notes every guarded file
// git tracks.
func (r *reader) askGit(q GitQuestion, by word) {
	if !r.placed() || r.at.Root == "" || !by.ok || by.glob {
		r.restored()
		return
	}
	q.Paths = guardedFiles
	r.ask(q)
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
	spec := word{lit: text, ok: p.ok, text: text}
	if r.reaches(spec) {
		return
	}
	switch clean := path.Clean(text); {
	case clean == "." || allParents(clean):
		r.restored()
	case strings.EqualFold(path.Base(clean), settingsDir):
		r.write(p.text)
	default:
		r.target(word{lit: text, ok: p.ok, text: text, glob: p.glob})
	}
}

// reaches notes the guarded files git tracks that spec, a pathspec, names
// or holds, and reports whether the hook could tell: it resolves to the
// root, a folder above it, or within it.
func (r *reader) reaches(spec word) bool {
	abs, ok := r.absolute(spec)
	if !ok || r.at.Root == "" {
		return false
	}
	_, within := r.resolved(spec)
	told := within || hasFoldedPrefix(r.at.Root, abs+"/")
	for _, f := range restorable {
		if full := r.at.Root + "/" + f; told && (strings.EqualFold(full, abs) || hasFoldedPrefix(full, abs+"/")) {
			r.write(f)
		}
	}
	return told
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
