package hook

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/repo"
)

// gitReadOnly are git's commands that write nothing of the work tree; any
// other the hook doesn't read apart may write every file git tracks.
var gitReadOnly = set("status", "log", "diff", "show", "add", "commit", "push", "fetch", "branch", "tag", "remote",
	"config", "blame", "annotate", "grep", "ls-files", "ls-tree", "ls-remote", "rev-parse", "rev-list", "describe", "reflog",
	"shortlog", "whatchanged", "worktree", "notes", "cat-file", "for-each-ref", "show-ref", "show-branch", "merge-base",
	"name-rev", "gc", "fsck", "prune", "maintenance", "clone", "init", "archive", "bundle", "format-patch", "help",
	"version", "check-ignore", "check-attr", "check-mailmap", "check-ref-format", "range-diff", "cherry", "count-objects",
	"diff-tree", "diff-files", "diff-index", "hash-object", "verify-commit", "verify-tag", "verify-pack", "var",
	"request-pull", "interpret-trailers", "stripspace", "column", "difftool", "get-tar-commit-id")

// gitLine is what a line's git commands have done that a later one's
// questions turn on, each asked of the repo as it stands before the line.
type gitLine struct {
	// head is where HEAD stands.
	head head
	// moved is whether HEAD has moved to a commit the hook can't name, so
	// a later question of HEAD or the index can't be asked; indexed whether
	// the index has changed apart from the work tree, so a later question
	// of the index can't be; committed whether HEAD has moved to a commit
	// on top of head, carrying the work tree's changes.
	moved, indexed, committed bool
	// stash is the stash list.
	stash stashList
	// away is whether the line sets where git finds its repo or work tree.
	away bool
}

// head is where a line's git commands leave HEAD: rev names its commit,
// and upstream the commit a pull takes by default, empty where the hook
// can't name it.
type head struct {
	rev, upstream string
}

// startHead is HEAD before the line.
var startHead = head{rev: "HEAD", upstream: "@{u}"}

// stashList is the stash list as a line's git commands leave it, told by
// the entries of the list before the line: a push of the line may have
// put one of its own on top, own; and the line has taken from the top
// gone of the entries before it, or as many as more beside, as a pop
// after a push that may have stashed nothing does. It's lost where the
// hook can't tell: after a second push, a push after the list changes
// some other way, or an entry taken from below the top.
type stashList struct {
	own, changed, lost bool
	gone, more         int
}

// at are the entries of the list before the line the n-th entry may be.
func (s stashList) at(n int) []int {
	lo, hi := s.gone+n, s.gone+s.more+n
	if s.own && n > 0 {
		lo--
	}
	var at []int
	for i := lo; i <= hi; i++ {
		at = append(at, i)
	}
	return at
}

// pushed is s after a push, which may stash nothing.
func (s stashList) pushed() stashList {
	if s.changed {
		return stashList{lost: true}
	}
	return stashList{own: true, changed: true}
}

// taken is s after the n-th entry is popped or dropped.
func (s stashList) taken(n int) stashList {
	switch {
	case n > 0:
		return stashList{lost: true}
	case s.own:
		s.own, s.more = false, s.more+1
	default:
		s.gone++
	}
	s.changed = true
	return s
}

// basis is what of the repo a question of git's is asked of, as it stands
// before the line: what a git command earlier in the line has moved, it
// can't be asked of.
type basis int

const (
	// ofCommits: commits the line names, and the work tree, which an
	// earlier git command writes only as its own questions say.
	ofCommits basis = iota
	// ofHead: HEAD too.
	ofHead
	// ofIndex: the index too, as which files git tracks.
	ofIndex
)

// gitOptions are a git command's options, as `git <command> -h` lists
// them: its short options that take no value, those that take one, from
// the rest of the word or the next, and those that take one only from the
// rest of the word; and its long ones, each led by = where it takes a
// value, so an abbreviation reads as the one option it begins. A long
// option led by no- is the one it negates.
type gitOptions struct {
	flags, valued, optional string
	long                    []string
}

func options(flags, valued, optional, long string) gitOptions {
	return gitOptions{flags: flags, valued: valued, optional: optional, long: strings.Fields(long)}
}

var gitCommandOptions = map[string]gitOptions{
	"checkout": options("lqmdtf23p", "bBU", "", "guess overlay auto-advance quiet recurse-submodules progress merge "+
		"=conflict detach track force =orphan overwrite-ignore ignore-other-worktrees ours theirs patch =unified "+
		"=inter-hunk-context ignore-skip-worktree-bits =pathspec-from-file pathspec-file-nul"),
	"switch": options("qmdtf", "cC", "", "=create =force-create guess discard-changes quiet recurse-submodules progress "+
		"merge =conflict detach track force =orphan overwrite-ignore ignore-other-worktrees"),
	"restore": options("SWqm23p", "sU", "", "=source staged worktree ignore-unmerged overlay quiet recurse-submodules "+
		"progress merge =conflict ours theirs patch =unified =inter-hunk-context ignore-skip-worktree-bits "+
		"=pathspec-from-file pathspec-file-nul"),
	"reset": options("qpN", "U", "", "quiet refresh mixed soft hard merge keep recurse-submodules patch auto-advance "+
		"=unified =inter-hunk-context intent-to-add =pathspec-from-file pathspec-file-nul"),
	"stash": options("kSpqua", "mU", "", "keep-index staged patch auto-advance =unified =inter-hunk-context quiet "+
		"include-untracked all =message =pathspec-from-file pathspec-file-nul index =label-ours =label-theirs =label-base"),
	"merge": options("nevq", "sXmF", "S", "stat summary compact-summary log squash commit edit =cleanup ff ff-only "+
		"rerere-autoupdate verify-signatures =strategy =strategy-option =message =file =into-name verbose quiet abort quit "+
		"continue allow-unrelated-histories progress gpg-sign autostash overwrite-ignore signoff verify"),
	"rebase": options("qvnfmi", "CxsX", "rS", "=onto keep-base verify quiet verbose stat =trailer signoff "+
		"committer-date-is-author-date reset-author-date ignore-whitespace =whitespace force-rebase ff continue skip abort "+
		"quit edit-todo show-current-patch apply merge interactive rerere-autoupdate =empty autosquash update-refs gpg-sign "+
		"autostash =exec rebase-merges fork-point =strategy =strategy-option root reschedule-failed-exec "+
		"reapply-cherry-picks keep-empty allow-empty-message"),
	"pull": options("vqnaftpk46", "sXo", "rSj", "verbose quiet progress recurse-submodules rebase stat compact-summary "+
		"log signoff squash commit edit =cleanup ff ff-only verify verify-signatures autostash =strategy =strategy-option "+
		"gpg-sign allow-unrelated-histories all append =upload-pack force tags prune jobs dry-run keep =depth "+
		"=shallow-since =shallow-exclude =deepen unshallow update-shallow =refmap =server-option ipv4 ipv6 "+
		"=negotiation-restrict =negotiation-tip =negotiation-include show-forced-updates set-upstream"),
	"cherry-pick": options("nesx", "mX", "S", "quit continue abort skip =cleanup no-commit commit edit signoff "+
		"=mainline rerere-autoupdate =strategy =strategy-option gpg-sign ff allow-empty allow-empty-message "+
		"keep-redundant-commits =empty"),
	"revert": options("nes", "mX", "S", "quit continue abort skip =cleanup no-commit commit edit signoff =mainline "+
		"rerere-autoupdate =strategy =strategy-option gpg-sign reference"),
	"apply": options("N3zRvq", "pC", "", "=exclude =include no-add add stat numstat summary check index intent-to-add "+
		"cached unsafe-paths apply 3way ours theirs union =build-fake-ancestor =whitespace ignore-space-change "+
		"ignore-whitespace reverse unidiff-zero reject allow-overlap verbose quiet inaccurate-eof recount =directory "+
		"allow-empty"),
	"clean": options("qnfidxX", "e", "", "quiet dry-run force interactive =exclude"),
	"rm":    options("nqfr", "", "", "dry-run quiet cached force ignore-unmatch sparse =pathspec-from-file pathspec-file-nul"),
	"mv":    options("vnfk", "", "", "verbose dry-run force sparse"),
	"checkout-index": options("afqnuz", "", "", "all ignore-skip-worktree-bits force quiet no-create create index stdin "+
		"temp =prefix =stage"),
	"read-tree": options("muinvq", "", "", "=index-output empty verbose trivial aggressive reset =prefix "+
		"=exclude-per-directory dry-run no-sparse-checkout sparse-checkout debug-unpack recurse-submodules quiet"),
}

// option is the long option name names, and whether it takes a value: the
// one of o's it is, or begins, or negates; empty where it names none of
// them, or begins several, which git refuses.
func (o gitOptions) option(name string) (string, bool) {
	match, valued, n := "", false, 0
	for _, l := range o.long {
		full, takes := strings.CutPrefix(l, "=")
		if full == name {
			return full, takes
		}
		if strings.HasPrefix(full, name) {
			match, valued, n = full, takes, n+1
		}
	}
	switch n {
	case 0:
		return o.negated(name)
	case 1:
		return match, valued
	}
	return "", false
}

// negated is the long option name names as no- and the one of o's it
// negates, which takes no value.
func (o gitOptions) negated(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "no-")
	if !ok || rest == "" {
		return "", false
	}
	if full, _ := o.option(rest); full != "" {
		return "no-" + full, false
	}
	return "", false
}

// expanded is ws, a git command's words, each abbreviated long option
// before any -- given as the option it names.
func (o gitOptions) expanded(ws []word) []word {
	out := slices.Clone(ws)
	for i, a := range out {
		if a.named("--") || a.named("--end-of-options") {
			break
		}
		long, isLong := strings.CutPrefix(a.lit, "--")
		name, value, given := strings.Cut(long, "=")
		if !a.ok || !isLong || name == "" {
			continue
		}
		if full, _ := o.option(name); full != "" && full != name {
			lit := "--" + full
			if given {
				lit += "=" + value
			}
			out[i] = word{lit: lit, ok: true, text: lit, head: lit, tail: lit}
		}
	}
	return out
}

// gitWords are a git command's words as its options leave them: the
// operands before any --, and those after it; and whether every option
// among them is one of the command's.
type gitWords struct {
	ops, paths []word
	known      bool
}

// read reads ws, a git command's words, as o's: an option of git's that
// takes a value takes it from the rest of the word or the next, a
// short one from the rest of its cluster. A computed word led by -, which
// may be any option, is none of o's.
func (o gitOptions) read(ws []word) gitWords {
	g := gitWords{known: true}
	ended := false
	for i := 0; i < len(ws); i++ {
		a := ws[i]
		switch {
		case a.named("--"):
			g.paths = slices.Clone(ws[i+1:])
			return g
		case a.named("--end-of-options") && !ended:
			ended = true
		case ended || a.named("-") || !a.ok && !strings.HasPrefix(a.head, "-"):
			g.ops = append(g.ops, a)
		case !a.ok:
			g.known = false
		case strings.HasPrefix(a.lit, "--"):
			name, _, given := strings.Cut(a.lit[2:], "=")
			full, valued := o.option(name)
			g.known = g.known && full != ""
			if valued && !given {
				i++
			}
		case strings.HasPrefix(a.lit, "-"):
			known, next := o.cluster(a.lit[1:])
			g.known = g.known && known
			if next {
				i++
			}
		default:
			g.ops = append(g.ops, a)
		}
	}
	return g
}

// cluster reports whether each of s, a cluster of short options, is one of
// o's, and whether the last takes the next word as its value.
func (o gitOptions) cluster(s string) (known, next bool) {
	for j := 0; j < len(s); j++ {
		switch c := s[j]; {
		case strings.IndexByte(o.valued, c) >= 0:
			return true, j == len(s)-1
		case strings.IndexByte(o.optional, c) >= 0:
			return true, false
		case strings.IndexByte(o.flags, c) < 0:
			return false, false
		}
	}
	return true, false
}

// all are g's operands, before and after any --.
func (g gitWords) all() []word { return slices.Concat(g.ops, g.paths) }

// has reports whether ws, a git command's words, give the option short,
// among a cluster of short ones, or long, with or without a value, before
// any --. A zero short or empty long is none.
func (o gitOptions) has(ws []word, short byte, long string) bool {
	_, ok := o.value(ws, short, long)
	return ok
}

// value is the value ws give the option short or long, empty where it
// takes none, and whether they give it.
func (o gitOptions) value(ws []word, short byte, long string) (word, bool) {
	var given word
	found := false
	for i := 0; i < len(ws); i++ {
		a := ws[i]
		if a.named("--") || a.named("--end-of-options") {
			break
		}
		if !a.ok {
			continue
		}
		if name, v, attached := strings.Cut(strings.TrimPrefix(a.lit, "--"), "="); strings.HasPrefix(a.lit, "--") {
			_, valued := o.option(name)
			value := word{lit: v, ok: true, text: v, head: v, tail: v}
			if valued && !attached && i+1 < len(ws) {
				i++
				value = ws[i]
			}
			if long != "" && name == long {
				given, found = value, true
			}
			continue
		}
		if !strings.HasPrefix(a.lit, "-") || a.lit == "-" {
			continue
		}
		if v, ok, next := o.shortValue(a.lit, short); ok {
			given, found = word{lit: v, ok: true, text: v, head: v, tail: v}, true
			if next && i+1 < len(ws) {
				given = ws[i+1]
			}
		}
		if _, next := o.cluster(strings.TrimPrefix(a.lit, "-")); next {
			i++
		}
	}
	return given, found
}

// shortValue is the value opt, a cluster of short options, gives c, and
// whether it gives c, and takes the value from the next word.
func (o gitOptions) shortValue(opt string, c byte) (value string, ok, next bool) {
	if c == 0 || !strings.HasPrefix(opt, "-") || strings.HasPrefix(opt, "--") {
		return "", false, false
	}
	for j := 1; j < len(opt); j++ {
		takes := strings.IndexByte(o.valued, opt[j]) >= 0 || strings.IndexByte(o.optional, opt[j]) >= 0
		switch {
		case opt[j] == c:
			return opt[j+1:], true, takes && j == len(opt)-1 && strings.IndexByte(o.valued, c) >= 0
		case takes:
			return "", false, false
		}
	}
	return "", false, false
}

// git notes what git writes of the work tree: a checkout or restore of a
// guarded file or of a folder that holds one, and a move of the work tree
// or of HEAD, which git tells; the plumbing that checks the index out, a
// patch, git rm and mv, a clone into the settings' folder, and a removal
// or move of the worktree that holds the root. A command it doesn't know,
// or a command given an option it doesn't know, may write every file git
// tracks. After git init, git may find another repo than it does before
// the line, so no later question can be asked.
func (r *reader) git(args []word) {
	sub, rest := gitCommand(args)
	o, tabled := gitCommandOptions[sub]
	rest = o.expanded(rest)
	if tabled && sub != "stash" && !o.read(rest).known {
		r.unknown()
		return
	}
	switch sub {
	case "":
		return
	case "checkout":
		r.checkout(o, rest)
	case "switch":
		r.switched(o, rest)
	case "restore":
		r.restore(o, rest)
	case "reset":
		r.reset(o, rest)
	case "stash":
		r.stash(o, rest)
	case "merge":
		r.merged(o, rest)
	case "rebase":
		r.rebased(o, rest)
	case "pull":
		r.pulled(o, rest, pullModeOf(args))
	case "cherry-pick":
		r.picked(o, rest, func(x string) string { return x + "^.." + x })
	case "revert":
		r.picked(o, rest, func(x string) string { return x + ".." + x + "^" })
	case "apply":
		r.patchedBy(o, rest)
	case "checkout-index":
		r.checkedOutIndex(o, rest)
	case "read-tree":
		r.readTree(o, rest)
	case "rm", "mv":
		r.removedByGit(o, sub, rest)
	case "clean":
		r.cleaned(o, rest)
	case "clone":
		if ops := operands(rest); len(ops) > 1 && r.settingsFolder(ops[len(ops)-1]) {
			r.write(ops[len(ops)-1].text)
		}
	case "worktree":
		r.worktree(rest)
	case "commit":
		r.committed(rest)
	case "init":
		r.gitState.away = true
	case "symbolic-ref":
		if len(operands(rest)) > 1 || slices.ContainsFunc(rest, func(a word) bool { return a.named("-d") || a.named("--delete") }) {
			r.gitState.moved = true
		}
	default:
		if !gitReadOnly[sub] {
			r.unknown()
		}
	}
}

// unknown notes a git command the hook can't read: it may write every
// file git tracks, and move HEAD anywhere.
func (r *reader) unknown() {
	r.restored()
	r.gitState.moved = true
}

// previous is the commit git's - names: the branch checked out before.
var previous = word{lit: "@{-1}", ok: true, text: "@{-1}", head: "@{-1}", tail: "@{-1}"}

// revs are ops with git's - given as the branch checked out before.
func revs(ops []word) []word {
	out := slices.Clone(ops)
	for i, a := range out {
		if a.named("-") {
			out[i] = previous
		}
	}
	return out
}

// headWord is the commit HEAD stands at, as a word.
func (r *reader) headWord() word {
	rev := r.gitState.head.rev
	return word{lit: rev, ok: true, text: rev, head: rev, tail: rev}
}

// relative matches a revision named from where HEAD stands, or from the
// branch checked out, as HEAD~1, ORIG_HEAD or @{-1}: once a git command of
// the line has moved HEAD, it names another commit than it does before the
// line.
var relative = regexp.MustCompile(`(?i)^@|(^|_)head($|[~^@:{])`)

// knows reports whether w is a word the hook can ask git about for the
// line: literal, and named apart from HEAD where the line has moved it,
// but for the upstream a pull takes, which the hook names itself.
func (r *reader) knows(w word) bool {
	switch {
	case !w.ok || w.glob:
		return false
	case r.gitState.head == startHead && !r.gitState.moved && !r.gitState.committed, w.lit == r.gitState.head.upstream:
		return true
	}
	return !relative.MatchString(w.lit)
}

// movedTo notes the work tree moved from HEAD to the commit target names,
// as a checkout or switch does: what differs between them, or with
// forced, what the work tree changes from it. HEAD then stands at target,
// and a pull takes its upstream, where created is false, and none the
// hook can name where it makes a branch there.
func (r *reader) movedTo(target word, m move) {
	switch {
	case m.forced:
		r.askGit(GitQuestion{Kind: GitChanged, Rev: target.lit}, ofCommits, target)
	case target.named("HEAD"), target.named("@"), target.lit == r.gitState.head.rev:
	default:
		r.fromHead(target)
	}
	r.standAt(target, m)
}

// move is how a checkout or switch moves: forced, discarding the work
// tree's changes, and created, making a branch.
type move struct {
	forced, created bool
}

// standAt notes HEAD moved to target, the commit it names, from where a
// pull takes target's upstream, or none the hook can name where m makes a
// branch.
func (r *reader) standAt(target word, m move) {
	if !r.knows(target) {
		r.gitState.moved = true
		return
	}
	upstream := ""
	if !m.created {
		upstream = target.lit + "@{u}"
	}
	if target.lit != r.gitState.head.rev || m.created {
		r.gitState.head = head{rev: target.lit, upstream: upstream}
		r.gitState.committed = false
	}
}

// fromHead notes the work tree moved from HEAD to the commit to names,
// which writes what differs between them, and where the line has
// committed on top of HEAD, what the commit carries.
func (r *reader) fromHead(to word) {
	h := r.headWord()
	r.askGit(GitQuestion{Kind: GitDiffers, Rev: h.lit + ".." + to.lit}, ofHead, to)
	if r.gitState.committed {
		r.discarded()
	}
}

// discarded notes the work tree's changes discarded.
func (r *reader) discarded() {
	r.askGit(GitQuestion{Kind: GitChanged, Rev: r.gitState.head.rev}, ofHead)
}

// checkout notes what git checkout writes: the paths after --, or after
// the commit it names, or with no --, every operand where the first is no
// commit; a patch's choice among them; with a lone operand, the work tree
// moved to the commit it names, or the path, as git tells it; and with
// -f, the changes it discards.
func (r *reader) checkout(o gitOptions, ws []word) {
	if r.fromFile(o, ws) {
		return
	}
	g := o.read(ws)
	g.ops = revs(g.ops)
	creates := o.has(ws, 'b', "") || o.has(ws, 'B', "") || o.has(ws, 't', "track") || o.has(ws, 'd', "detach")
	m := move{forced: o.has(ws, 'f', "force"), created: creates}
	switch {
	case o.has(ws, 0, "orphan"):
		r.orphan(g.ops)
	case o.has(ws, 'p', "patch"):
		r.patchRestore(g)
	case len(g.paths) > 0:
		r.pathspecs(g.paths, sourceOf(g.ops, false))
	case len(g.ops) > 1 && !creates:
		r.pathspecs(g.ops[:1], source{})
		r.pathspecs(g.ops[1:], sourceOf(g.ops, true))
	case len(g.ops) == 1 && (creates || g.ops[0].lit == previous.lit || g.ops[0].named("HEAD") || g.ops[0].named("@")):
		r.movedTo(g.ops[0], m)
	case len(g.ops) == 1 && !r.pathspecs(g.ops, source{}):
		r.lone(g.ops[0], m)
	case len(g.ops) == 0:
		if m.forced {
			r.discarded()
		}
		if creates {
			r.standAt(r.headWord(), move{created: true})
		}
	}
}

// orphan notes a checkout of an unborn branch: the work tree moved to the
// start point ops name, where they name one, and else left as it is.
// HEAD then stands at no commit.
func (r *reader) orphan(ops []word) {
	if len(ops) > 0 {
		r.fromHead(ops[0])
	}
	r.gitState.moved = true
}

// lone notes git checkout's lone operand x, which names no guarded path:
// a move to the commit it names, or a restore of the path, as git tells
// it. With -f, the move writes what the work tree changes from x, and
// a path, nothing guarded.
func (r *reader) lone(x word, m move) {
	if m.forced {
		r.askGit(GitQuestion{Kind: GitChanged, Rev: x.lit, Gate: x.lit}, ofCommits, x)
	} else {
		r.askGit(GitQuestion{Kind: GitCheckout, Rev: x.lit, From: r.gitState.head.rev}, ofHead, x)
	}
	r.standAt(x, m)
}

// patchRestore notes a checkout's patch, which may restore any of the
// paths it names from the commit before them, or the index where there's
// none; and naming none, any guarded file git tracks. With no --, the
// first operand is a path where it names a guarded one, and else may be
// the commit.
func (r *reader) patchRestore(g gitWords) {
	ops := g.ops
	switch {
	case len(g.paths) > 0:
		r.pathspecs(g.paths, sourceOf(ops, false))
	case len(ops) == 0:
		r.restoredFrom("", nil, source{})
	case r.pathspecs(ops[:1], source{}):
		r.pathspecs(ops[1:], source{})
	case len(ops) == 1:
		r.restoredFrom("", nil, source{commit: &ops[0]})
	default:
		r.pathspecs(ops[1:], source{commit: &ops[0], maybe: true})
	}
}

// source is where a restore takes the files it writes: the index, where
// commit is nil, or the commit it names, or where maybe, either, as git
// tells commit is a commit; and HEAD, where head.
type source struct {
	commit      *word
	maybe, head bool
}

// sourceOf is the source of a restore whose operands before its paths are
// ops: the commit the first names, or the index where there are none.
func sourceOf(ops []word, maybe bool) source {
	if len(ops) == 0 {
		return source{}
	}
	return source{commit: &ops[0], maybe: maybe}
}

// switched notes what git switch writes: the work tree moved to the
// branch or start point it names, - the one before, none for a branch it
// makes where it stands, the whole tree for an orphan, which starts
// empty, and the changes it discards.
func (r *reader) switched(o gitOptions, ws []word) {
	if o.has(ws, 0, "orphan") {
		r.unknown()
		return
	}
	g := o.read(ws)
	m := move{
		forced:  o.has(ws, 'f', "force") || o.has(ws, 0, "discard-changes"),
		created: o.has(ws, 'c', "create") || o.has(ws, 'C', "force-create") || o.has(ws, 'd', "detach"),
	}
	if ops := revs(g.all()); len(ops) > 0 {
		r.movedTo(ops[0], m)
		return
	}
	if m.forced {
		r.discarded()
	}
	if m.created {
		r.standAt(r.headWord(), move{created: true})
	}
}

// restore notes what git restore writes of the work tree: the paths it
// names, from the commit --source names, or HEAD where it restores the
// index too, or else the index; every guarded file git tracks for a patch
// with none. Where it restores the index alone, the work tree is
// untouched.
func (r *reader) restore(o gitOptions, ws []word) {
	if r.fromFile(o, ws) {
		return
	}
	staged, worktree := o.has(ws, 'S', "staged"), o.has(ws, 'W', "worktree")
	if staged && !worktree {
		r.gitState.indexed = true
		return
	}
	src := source{head: staged}
	if s, ok := o.value(ws, 's', "source"); ok {
		src = source{commit: &s}
	}
	paths := o.read(ws).all()
	if len(paths) == 0 && o.has(ws, 'p', "patch") {
		r.restoredFrom("", nil, src)
		return
	}
	r.pathspecs(paths, src)
}

// reset notes what git reset writes: a hard or merge reset, what the work
// tree changes from the commit it names; a keep reset, what differs
// between HEAD and it. Each moves HEAD to it; a mixed reset, or one of
// paths, changes the index alone.
func (r *reader) reset(o gitOptions, ws []word) {
	g := o.read(ws)
	discards := o.has(ws, 0, "hard") || o.has(ws, 0, "merge")
	keeps := o.has(ws, 0, "keep")
	if len(g.paths) > 0 || len(g.ops) > 1 || o.has(ws, 'p', "patch") || o.has(ws, 0, "pathspec-from-file") {
		r.gitState.indexed = true
		return
	}
	if len(g.ops) == 0 {
		switch {
		case discards:
			r.discarded()
		case !keeps && !o.has(ws, 0, "soft"):
			r.gitState.indexed = true
		}
		return
	}
	target := g.ops[0]
	switch {
	case discards:
		r.askGit(GitQuestion{Kind: GitChanged, Rev: target.lit}, ofCommits, target)
	case keeps:
		r.fromHead(target)
	case !o.has(ws, 0, "soft"):
		r.gitState.indexed = true
	}
	r.resetTo(target)
}

// resetTo notes HEAD reset to target, the branch it's on kept, so a pull
// still takes its upstream.
func (r *reader) resetTo(target word) {
	switch {
	case !r.knows(target):
		r.gitState.moved = true
	case target.lit != r.gitState.head.rev:
		r.gitState.head.rev = target.lit
		r.gitState.committed = false
	}
}

// stash notes what git stash writes: a push takes the work tree's changes
// away, and with -u or -a, the files git doesn't track, or ignores too; an
// apply or pop puts a stash's back, its untracked files too, and a branch
// first checks out the commit the stash was made at. Each stash is asked
// about as the list before the line holds it.
func (r *reader) stash(o gitOptions, ws []word) {
	g := o.read(ws)
	sub := "push"
	if len(g.ops) > 0 {
		sub = g.ops[0].text
	}
	switch sub {
	case "list", "show", "create", "export":
		return
	case "clear", "store", "import":
		r.gitState.stash = stashList{lost: true}
		return
	}
	if !g.known {
		r.gitState.stash = stashList{lost: true}
		r.gitState.moved = true
		r.gitWrites(guardedFiles)
		return
	}
	switch sub {
	case "drop":
		r.gitState.stash = r.taken(stashAt(g.ops, 1))
	case "apply":
		r.applied(stashAt(g.ops, 1))
	case "pop":
		s := stashAt(g.ops, 1)
		r.applied(s)
		r.gitState.stash = r.taken(s)
	case "branch":
		s := stashAt(g.ops, 2)
		for _, name := range r.stashNames(s) {
			r.fromHead(word{lit: name + "^1", ok: s.w.ok, text: name + "^1"})
		}
		r.applied(s)
		r.gitState.stash = r.taken(s)
		r.gitState.moved = true
	default:
		r.discarded()
		if o.has(ws, 'u', "include-untracked") {
			r.askGit(GitQuestion{Kind: GitUntracked, Files: guardedFiles}, ofIndex)
		}
		if o.has(ws, 'a', "all") {
			r.askGit(GitQuestion{Kind: GitOthers, Files: guardedFiles}, ofIndex)
		}
		r.gitState.stash = r.gitState.stash.pushed()
	}
}

// stashRef is a stash a stash command names: the n-th of the list as it
// stands, where numbered, or else the word w names.
type stashRef struct {
	w        word
	n        int
	numbered bool
}

// stashNumber matches a stash named by its place in the list.
var stashNumber = regexp.MustCompile(`^(?:stash@\{)?([0-9]+)\}?$`)

// stashAt is the stash ops name at i, the top of the list where they name
// none.
func stashAt(ops []word, i int) stashRef {
	if i >= len(ops) {
		return stashRef{w: word{lit: "stash@{0}", ok: true, text: "stash@{0}"}, numbered: true}
	}
	w := ops[i]
	if m := stashNumber.FindStringSubmatch(w.lit); w.ok && m != nil && (strings.HasPrefix(w.lit, "stash@{") == strings.HasSuffix(w.lit, "}")) {
		n, err := strconv.Atoi(m[1])
		return stashRef{w: w, n: n, numbered: err == nil}
	}
	return stashRef{w: w}
}

// stashNames are the stashes of the list before the line s may name; none
// where the hook can't tell.
func (r *reader) stashNames(s stashRef) []string {
	list := r.gitState.stash
	switch {
	case list.lost:
		return nil
	case s.numbered:
		var names []string
		for _, i := range list.at(s.n) {
			names = append(names, "stash@{"+strconv.Itoa(i)+"}")
		}
		return names
	case !list.changed && s.w.ok:
		return []string{s.w.lit}
	}
	return nil
}

// taken is the stash list once s is popped or dropped.
func (r *reader) taken(s stashRef) stashList {
	if !s.numbered {
		return stashList{lost: true}
	}
	return r.gitState.stash.taken(s.n)
}

// applied notes the stash s names put back on the work tree: its changes,
// and the untracked files it took, where it took any; every guarded file
// where the hook can't tell which stash it is.
func (r *reader) applied(s stashRef) {
	names := r.stashNames(s)
	if len(names) == 0 {
		r.gitWrites(guardedFiles)
		return
	}
	for _, name := range names {
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: name + "^1.." + name, Gate: name}, ofCommits, s.w)
		r.askGit(GitQuestion{Kind: GitTree, Rev: name + "^3", Gate: name + "^3", Files: guardedFiles}, ofCommits, s.w)
	}
}

// cleaned notes what git clean removes: the files git neither tracks nor
// ignores, and with -x or -X, those it ignores too.
func (r *reader) cleaned(o gitOptions, ws []word) {
	if o.has(ws, 'n', "dry-run") {
		return
	}
	kind := GitUntracked
	if o.has(ws, 'x', "") || o.has(ws, 'X', "") {
		kind = GitOthers
	}
	r.askGit(GitQuestion{Kind: kind, Files: guardedFiles}, ofIndex)
}

// merged notes what git merge writes: what each commit it merges brings
// since it parted from HEAD, or the upstream branch's where it names none,
// and with --abort, the work tree put back as it was before.
func (r *reader) merged(o gitOptions, ws []word) {
	switch {
	case o.has(ws, 0, "quit"):
		return
	case o.has(ws, 0, "abort"):
		r.restored()
	case o.has(ws, 0, "continue"):
	default:
		r.across(revs(o.read(ws).all()))
	}
	r.gitState.moved = true
}

// across notes the work tree moved by what each of commits brings since
// HEAD parted from it, the upstream branch where there are none.
func (r *reader) across(commits []word) {
	if len(commits) == 0 {
		r.toUpstream(func(up word) { r.across([]word{up}) })
		return
	}
	h := r.headWord()
	for _, c := range commits {
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: h.lit + "..." + c.lit}, ofHead, c)
	}
}

// toUpstream calls ask with the commit a pull takes by default, or notes
// every file git tracks where the hook can't name it.
func (r *reader) toUpstream(ask func(word)) {
	up := r.gitState.head.upstream
	if up == "" || r.gitState.moved {
		r.restored()
		return
	}
	ask(word{lit: up, ok: true, text: up, head: up, tail: up})
}

// rebased notes what git rebase writes: the commit it rebases onto checked
// out first, then HEAD's own commits put back, what differs between HEAD
// and it; the upstream branch where it names none. Any other rebase, or
// one it goes on with or abandons, may write every file git tracks.
func (r *reader) rebased(o gitOptions, ws []word) {
	ops := revs(o.read(ws).all())
	switch {
	case o.has(ws, 0, "quit"), o.has(ws, 0, "edit-todo"), o.has(ws, 0, "show-current-patch"):
		return
	case o.has(ws, 0, "abort"), o.has(ws, 0, "continue"), o.has(ws, 0, "skip"), o.has(ws, 0, "onto"),
		o.has(ws, 0, "root"), o.has(ws, 0, "keep-base"), len(ops) > 1:
		r.restored()
	case len(ops) == 1:
		r.fromHead(ops[0])
	default:
		r.toUpstream(r.fromHead)
	}
	r.gitState.moved = true
}

// plainName matches a remote's name, or a branch's, as a pull names it:
// no URL, path or refspec.
var plainName = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// pullMode is how a pull takes what it pulls: as git's config in the repo
// says, rebasing, merging, or either, as config git's own options set
// may say.
type pullMode int

const (
	byConfig pullMode = iota
	rebasing
	merging
	eitherWay
)

// configuresPull matches a setting of git's config that says how a pull
// takes what it pulls.
var configuresPull = regexp.MustCompile(`(?i)^(pull\.rebase|branch\..*\.rebase)(=|$)`)

// pullModeOf is how git's own options among args, a git command's words,
// say a pull takes what it pulls: either way where one sets config that
// says, or sets config the hook can't read.
func pullModeOf(args []word) pullMode {
	for i := 0; i+1 < len(args) && args[i].option(); i++ {
		a := args[i]
		name, value, attached := strings.Cut(a.lit, "=")
		switch {
		case a.named("-c"), a.named("--config-env"):
			i++
			value = args[i].lit
			if !args[i].ok || configuresPull.MatchString(value) {
				return eitherWay
			}
		case name == "--config-env" && attached && configuresPull.MatchString(value):
			return eitherWay
		case takesValue(a.lit, "C", gitValuedOptions):
			i++
		}
	}
	return byConfig
}

// pulled notes what git pull writes: what the commit it pulls brings, the
// upstream branch's, or the remote branch it names, as a rebase or a
// merge writes, as its options, git's own, or else git's config say.
// Every file git tracks where it pulls a refspec, a URL or several
// branches.
func (r *reader) pulled(o gitOptions, ws []word, mode pullMode) {
	ops := o.read(ws).all()
	switch {
	case len(ops) == 2 && plainName.MatchString(ops[0].lit) && !strings.Contains(ops[0].lit, "/") &&
		plainName.MatchString(ops[1].lit) && !strings.HasPrefix(ops[1].lit, "refs/"):
		target := ops[0].lit + "/" + ops[1].lit
		if ops[0].lit == "." {
			target = ops[1].lit
		}
		r.pull(word{lit: target, ok: true, text: target, head: target, tail: target}, pullModeIn(o, ws, mode))
	case len(ops) == 0, len(ops) == 1 && plainName.MatchString(ops[0].lit) && !strings.Contains(ops[0].lit, "/"):
		r.toUpstream(func(up word) { r.pull(up, pullModeIn(o, ws, mode)) })
	default:
		r.restored()
	}
	r.gitState.moved = true
}

// pull notes a pull of target onto HEAD, taken as mode says.
func (r *reader) pull(target word, mode pullMode) {
	switch mode {
	case byConfig:
		r.askGit(GitQuestion{Kind: GitPull, Rev: target.lit, From: r.gitState.head.rev}, ofHead, target)
		if r.gitState.committed {
			r.discarded()
		}
	case rebasing:
		r.fromHead(target)
	case merging:
		r.across([]word{target})
	case eitherWay:
		r.fromHead(target)
		r.across([]word{target})
	}
}

// pullModeIn is how a pull's words ws say it takes what it pulls, the last
// of its options that says, or mode where none does.
func pullModeIn(o gitOptions, ws []word, mode pullMode) pullMode {
	modeOf := func(v string) pullMode {
		if slices.Contains([]string{"false", "no", "off", "0"}, strings.ToLower(v)) {
			return merging
		}
		return rebasing
	}
	for _, a := range ws {
		switch {
		case a.named("--") || a.named("--end-of-options"):
			return mode
		case a.named("--no-rebase"):
			mode = merging
		case a.named("--rebase"):
			mode = rebasing
		case a.ok && strings.HasPrefix(a.lit, "--rebase="):
			mode = modeOf(strings.TrimPrefix(a.lit, "--rebase="))
		default:
			if v, ok, _ := o.shortValue(a.lit, 'r'); a.ok && ok {
				mode = modeOf(v)
			}
		}
	}
	return mode
}

// picked notes what git cherry-pick or revert writes: what each commit it
// names brings, or takes away, as change gives its range; every file git
// tracks for none, a range of commits, a merge's, or a pick it goes on
// with or abandons.
func (r *reader) picked(o gitOptions, ws []word, change func(string) string) {
	ops := revs(o.read(ws).all())
	switch {
	case o.has(ws, 0, "quit"):
		return
	case o.has(ws, 0, "abort"), o.has(ws, 0, "continue"), o.has(ws, 0, "skip"), o.has(ws, 'm', "mainline"), len(ops) == 0:
		r.unknown()
		return
	}
	for _, x := range ops {
		if x.ok && (strings.Contains(x.lit, "..") || strings.HasPrefix(x.lit, "^")) {
			r.restored()
			continue
		}
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: change(x.lit)}, ofCommits, x)
	}
	r.gitState.moved = true
}

// patchedBy notes what git apply writes: the files each patch it names
// touches, as git tells them, or any file, for a patch on stdin or paths
// its options change; none where it only reports. A patch applied to the
// index alone changes the index apart from the work tree.
func (r *reader) patchedBy(o gitOptions, ws []word) {
	reports := o.has(ws, 0, "check") || o.has(ws, 0, "stat") || o.has(ws, 0, "numstat") || o.has(ws, 0, "summary")
	switch {
	case reports && !o.has(ws, 0, "apply"):
		return
	case o.has(ws, 0, "cached"):
		r.gitState.indexed = true
		return
	}
	ops := o.read(ws).all()
	moves := o.has(ws, 'p', "") || o.has(ws, 0, "directory") || o.has(ws, 0, "include") || o.has(ws, 0, "exclude") ||
		o.has(ws, 0, "unsafe-paths")
	if len(ops) == 0 || moves {
		r.target(anyFile)
		return
	}
	for _, p := range ops {
		if p.named("-") {
			r.target(anyFile)
			continue
		}
		r.askGit(GitQuestion{Kind: GitApplies, Rev: p.lit, Files: guardedFiles}, ofCommits, p)
	}
}

// checkedOutIndex notes what git checkout-index writes: the paths it
// names, or every file of the index, from the index; every guarded file
// where it writes them under a prefix.
func (r *reader) checkedOutIndex(o gitOptions, ws []word) {
	switch {
	case o.has(ws, 0, "temp"):
	case o.has(ws, 0, "prefix"):
		r.gitWrites(guardedFiles)
	case o.has(ws, 'a', "all") || o.has(ws, 0, "stdin"):
		r.askGit(GitQuestion{Kind: GitUnstaged}, ofIndex)
	default:
		r.pathspecs(o.read(ws).all(), source{})
	}
}

// readTree notes what git read-tree writes: with -u, the work tree moved to
// the trees it reads, which may be any; else the index alone.
func (r *reader) readTree(o gitOptions, ws []word) {
	switch {
	case o.has(ws, 'n', "dry-run"):
	case o.has(ws, 'u', ""):
		r.unknown()
	default:
		r.gitState.indexed = true
	}
}

// removedByGit notes what git rm or mv writes, as rm or mv do, but for an
// rm of the index alone, which changes the index alone.
func (r *reader) removedByGit(o gitOptions, sub string, ws []word) {
	if sub == "rm" && o.has(ws, 0, "cached") {
		r.gitState.indexed = true
		return
	}
	r.writer(sub, ws)
}

// worktree notes a git worktree remove or move of the worktree that holds
// the root, which writes every guarded file: as a path, or by the name git
// takes a worktree's last folder as.
func (r *reader) worktree(ws []word) {
	ops := operands(ws)
	if len(ops) < 2 || !ops[0].named("remove") && !ops[0].named("move") {
		return
	}
	w := ops[1]
	top := r.at.Top
	if top == "" {
		top = r.at.Root
	}
	byName := w.ok && top != "" && !strings.Contains(w.lit, "/") && strings.EqualFold(w.lit, path.Base(top))
	if !w.ok || w.glob || byName || r.holdsGuarded(w) {
		r.gitWrites(guardedFiles)
	}
}

// committed notes a git commit: HEAD moved on top of where it stands,
// carrying the work tree's changes, or with --amend, to a commit the hook
// can't name.
func (r *reader) committed(ws []word) {
	for _, a := range ws {
		if a.named("--") {
			break
		}
		if name, ok := strings.CutPrefix(a.lit, "--"); a.ok && ok && len(name) >= 2 && strings.HasPrefix("amend", name) {
			r.gitState.moved = true
			return
		}
	}
	r.gitState.committed = true
}

// askGit asks git q from each folder the command may run in, about the
// guarded files there, as askAt does.
func (r *reader) askGit(q GitQuestion, b basis, by ...word) {
	for _, d := range r.here() {
		r.askAt(d, q, b, by...)
	}
}

// askAt asks git q from the folder d, of what b says, about q's Specs, or
// the guarded files there. Where the hook can't place the command, by,
// git's words q is asked of, aren't ones it knows, the line sets where
// git finds its repo, or a git command of the line has moved what q is
// asked of, it notes q's Files, by default every guarded file git tracks.
// A quoted word's git commands ask nothing.
func (r *reader) askAt(d string, q GitQuestion, b basis, by ...word) {
	if r.quoted > 0 {
		return
	}
	if q.Files == nil {
		q.Files = restorable
	}
	moved := b >= ofHead && r.gitState.moved || b == ofIndex && r.gitState.indexed
	if d == "" || r.gitState.away || moved || slices.ContainsFunc(by, func(w word) bool { return !r.knows(w) }) {
		r.writeAll(q.Files)
		return
	}
	q.Dir = d
	if q.Specs == nil {
		q.Specs = r.specs(d)
	}
	r.ask(q)
}

// specs are the pathspecs of the guarded files git is asked about from
// the folder d, each from the top of its work tree, case folded: the
// root's own, where d is in the root's work tree; else any terrace.hcl,
// and the settings of any folder named as Claude Code's.
func (r *reader) specs(d string) []string {
	if specs, ok := r.rootSpecs(d, guardedFiles); ok {
		return specs
	}
	return []string{":(top,glob,icase)**/" + repo.ConfigFile, ":(top,glob,icase)**/" + settingsDir + "/settings*.json"}
}

// rootSpecs are the pathspecs of files, guarded files of the root, from
// the top of the work tree, case folded; false where d isn't in the
// root's work tree.
func (r *reader) rootSpecs(d string, files []string) ([]string, bool) {
	top := r.at.Top
	if r.at.Root == "" || top == "" || !within(r.real(d), top) {
		return nil, false
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(r.at.Root, top), "/")
	specs := make([]string, len(files))
	for i, f := range files {
		specs[i] = ":(top,icase)" + path.Join(rel, f)
	}
	return specs, true
}

// fromFile notes every guarded file where git reads its pathspecs from a
// file, and reports whether it does.
func (r *reader) fromFile(o gitOptions, ws []word) bool {
	if !o.has(ws, 0, "pathspec-from-file") {
		return false
	}
	r.gitWrites(guardedFiles)
	return true
}

// pathspecs notes the guarded files git pathspecs reach, restored from
// src, and reports whether they reach any.
func (r *reader) pathspecs(specs []word, src source) bool {
	reached := false
	for _, p := range specs {
		reached = r.pathspec(p, src) || reached
	}
	return reached
}

// pathspec notes the guarded files the pathspec p reaches, restored from
// src, and reports whether it reaches any: one it names exactly, or the
// ones git tracks that it holds and src would change, from each folder the
// command may run in where the hook can tell, :/ from the top of the work
// tree; every guarded file git tracks for a pathspec of git's other
// magic, or a glob, which git matches itself.
func (r *reader) pathspec(p word, src source) bool {
	text, top := strings.CutPrefix(p.text, ":/")
	switch {
	case strings.HasPrefix(p.text, ":") && !top, p.ok && strings.ContainsAny(text, "*?["), top && (text == "" || r.at.Top == ""):
		r.restored()
		return true
	case top:
		text = path.Join(r.at.Top, text)
	}
	spec := word{lit: text, ok: p.ok, text: text}
	reached := false
	for _, d := range r.here() {
		reached = r.reaches(d, spec, src) || reached
	}
	return reached
}

// reaches notes the guarded files spec, a pathspec read from the folder d,
// reaches, restored from src, and reports whether it reaches any: by its
// name where the hook can't resolve it.
func (r *reader) reaches(d string, spec word, src source) bool {
	abs := ""
	if spec.ok {
		abs = r.joined(d, spec.text)
	}
	if abs == "" || r.at.Root == "" {
		return r.reachesByName(spec)
	}
	if f := r.watched(abs); f != "" {
		r.write(f)
		return true
	}
	real := r.real(abs)
	reached := false
	var held []string
	for _, f := range guardedFiles {
		switch full := r.at.Root + "/" + f; {
		case strings.EqualFold(full, real):
			r.write(f)
			reached = true
		case slices.Contains(restorable, f) && within(full, real):
			held = append(held, f)
		}
	}
	if len(held) > 0 {
		r.restoredFrom(d, held, src)
	}
	return reached || len(held) > 0
}

// restoredFrom notes held, guarded files of the root a restore from src
// reaches from the folder d, every guarded file where held is nil, as git
// tells it would change them.
func (r *reader) restoredFrom(d string, held []string, src source) {
	q := GitQuestion{Kind: GitUnstaged, Files: held}
	if held != nil {
		specs, ok := r.rootSpecs(d, held)
		if !ok {
			r.gitWrites(held)
			return
		}
		q.Specs = specs
	}
	ask := func(q GitQuestion, b basis, by ...word) {
		if held == nil {
			r.askGit(q, b, by...)
		} else {
			r.askAt(d, q, b, by...)
		}
	}
	switch {
	case src.head:
		q.Kind, q.Rev = GitChanged, r.gitState.head.rev
		ask(q, ofHead)
	case src.commit == nil:
		ask(q, ofIndex)
	default:
		c := *src.commit
		changed := q
		changed.Kind, changed.Rev = GitChanged, c.lit
		if src.maybe {
			changed.Gate = c.lit
			ask(q, ofIndex)
		}
		ask(changed, ofCommits, c)
	}
}

// reachesByName notes the guarded files spec reaches by its name: every
// one git tracks for a folder that may hold the root, the settings'
// folder, or a guarded file's path.
func (r *reader) reachesByName(spec word) bool {
	switch clean := path.Clean(spec.text); {
	case spec.text == "":
		return false
	case clean == "." || allParents(clean):
		r.restored()
	case strings.EqualFold(path.Base(clean), settingsDir):
		r.write(spec.text)
	case r.guarded(spec):
		r.write(spec.text)
	default:
		return false
	}
	return true
}

// restored notes the guarded files git tracks, which a restore of the
// whole tree writes.
func (r *reader) restored() { r.gitWrites(restorable) }

// gitWrites notes files as a git command's that the hook can't ask git
// about, but for a quoted word's.
func (r *reader) gitWrites(files []string) {
	if r.quoted == 0 {
		r.writeAll(files)
	}
}

// gitValuedOptions are git's own long options that take the word after
// them as their value.
var gitValuedOptions = []string{"git-dir", "work-tree", "namespace", "super-prefix", "config-env"}

// gitCommand is the git command args run, and its words, past git's own
// options: -C, -c and the long ones that take a value take the word after
// them.
func gitCommand(args []word) (string, []word) {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case !strings.HasPrefix(a.text, "-"):
			return a.text, args[i+1:]
		case takesValue(a.text, "Cc", gitValuedOptions):
			i++
		}
	}
	return "", nil
}
