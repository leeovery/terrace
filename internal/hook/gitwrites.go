package hook

import (
	"path"
	"slices"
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

// gitMovesHead are git's commands among those that write nothing of the
// work tree that move what a later one's questions are asked of: HEAD, or
// the remote branches a later one may name.
var gitMovesHead = set("commit", "fetch")

// gitOptions are a git command's options as the hook reads them: each of
// its long ones, led by = where it takes a value, so an abbreviation reads
// as the one option it begins; and the short ones that take a value.
type gitOptions struct {
	long   []string
	valued string
}

var gitCommandOptions = map[string]gitOptions{
	"checkout": {valued: "bB", long: strings.Fields("quiet progress no-progress force ours theirs =orphan track no-track guess " +
		"no-guess detach ignore-skip-worktree-bits merge =conflict patch ignore-other-worktrees overwrite-ignore " +
		"no-overwrite-ignore recurse-submodules no-recurse-submodules overlay no-overlay =pathspec-from-file pathspec-file-nul")},
	"switch": {valued: "cC", long: strings.Fields("=create =force-create detach guess no-guess force discard-changes merge " +
		"=conflict quiet progress no-progress track no-track =orphan ignore-other-worktrees recurse-submodules no-recurse-submodules")},
	"restore": {valued: "s", long: strings.Fields("=source patch worktree staged quiet progress no-progress ours theirs merge " +
		"=conflict ignore-unmerged ignore-skip-worktree-bits recurse-submodules no-recurse-submodules overlay no-overlay " +
		"=pathspec-from-file pathspec-file-nul")},
	"reset": {long: strings.Fields("quiet no-quiet refresh no-refresh soft mixed hard merge keep recurse-submodules " +
		"no-recurse-submodules patch intent-to-add =pathspec-from-file pathspec-file-nul")},
	"stash": {valued: "m", long: strings.Fields("patch staged keep-index no-keep-index include-untracked no-include-untracked " +
		"all quiet =message =pathspec-from-file pathspec-file-nul index")},
	"merge": {valued: "mFsX", long: strings.Fields("commit no-commit edit no-edit =cleanup ff no-ff ff-only gpg-sign no-gpg-sign " +
		"log no-log signoff no-signoff stat no-stat squash no-squash verify no-verify =strategy =strategy-option " +
		"verify-signatures no-verify-signatures summary no-summary quiet verbose progress no-progress autostash no-autostash " +
		"allow-unrelated-histories =message =into-name =file rerere-autoupdate no-rerere-autoupdate overwrite-ignore " +
		"no-overwrite-ignore abort quit continue")},
	"rebase": {valued: "sXx", long: strings.Fields("=onto keep-base continue skip abort quit edit-todo show-current-patch apply " +
		"merge empty keep-empty no-keep-empty reapply-cherry-picks no-reapply-cherry-picks allow-empty-message =strategy " +
		"=strategy-option rerere-autoupdate no-rerere-autoupdate gpg-sign no-gpg-sign quiet verbose stat no-stat no-verify " +
		"verify force-rebase no-ff fork-point no-fork-point ignore-whitespace whitespace committer-date-is-author-date " +
		"ignore-date signoff interactive rebase-merges no-rebase-merges update-refs no-update-refs =exec root autosquash " +
		"no-autosquash autostash no-autostash reschedule-failed-exec no-reschedule-failed-exec")},
	"pull": {valued: "sX", long: strings.Fields("quiet verbose recurse-submodules no-recurse-submodules commit no-commit edit " +
		"no-edit =cleanup ff no-ff ff-only gpg-sign no-gpg-sign log no-log signoff no-signoff stat no-stat squash no-squash " +
		"verify no-verify =strategy =strategy-option verify-signatures no-verify-signatures summary no-summary autostash " +
		"no-autostash allow-unrelated-histories rebase no-rebase all append atomic =depth =deepen =shallow-since " +
		"=shallow-exclude unshallow update-shallow force keep prefetch =upload-pack progress =server-option set-upstream " +
		"ipv4 ipv6 tags no-tags prune dry-run")},
	"cherry-pick": {valued: "msX", long: strings.Fields("edit no-edit =cleanup ff allow-empty allow-empty-message " +
		"keep-redundant-commits =empty =mainline no-commit signoff gpg-sign no-gpg-sign =strategy =strategy-option " +
		"rerere-autoupdate no-rerere-autoupdate continue skip quit abort")},
	"revert": {valued: "msX", long: strings.Fields("edit no-edit =cleanup =mainline no-commit gpg-sign no-gpg-sign signoff " +
		"=strategy =strategy-option rerere-autoupdate no-rerere-autoupdate reference continue skip quit abort")},
	"apply": {valued: "pC", long: strings.Fields("stat numstat summary check index intent-to-add 3way ours theirs union " +
		"=build-fake-ancestor reverse reject unidiff-zero apply no-add allow-binary-replacement binary =exclude =include " +
		"ignore-space-change ignore-whitespace =whitespace inaccurate-eof verbose quiet recount =directory unsafe-paths " +
		"allow-empty cached")},
	"clean":          {valued: "e", long: strings.Fields("force interactive dry-run quiet =exclude")},
	"rm":             {long: strings.Fields("force dry-run cached ignore-unmatch sparse quiet =pathspec-from-file pathspec-file-nul")},
	"mv":             {long: strings.Fields("force dry-run verbose sparse")},
	"checkout-index": {long: strings.Fields("all force quiet no-create index stdin temp ignore-skip-worktree-bits =prefix =stage")},
	"read-tree": {long: strings.Fields("reset trivial aggressive =prefix =index-output no-sparse-checkout empty dry-run verbose " +
		"recurse-submodules no-recurse-submodules")},
}

// longValued are o's long options that take a value.
func (o gitOptions) longValued() []string {
	var out []string
	for _, l := range o.long {
		if name, ok := strings.CutPrefix(l, "="); ok {
			out = append(out, name)
		}
	}
	return out
}

// option is the long option name names: itself, or the one option of o it
// begins; empty where it begins none, or several, which git refuses.
func (o gitOptions) option(name string) string {
	match := ""
	for _, l := range o.long {
		l = strings.TrimPrefix(l, "=")
		switch {
		case l == name:
			return l
		case !strings.HasPrefix(l, name):
		case match != "":
			return ""
		default:
			match = l
		}
	}
	return match
}

// expanded is ws, a git command's words, each abbreviated long option
// before any -- given as the option it names.
func (o gitOptions) expanded(ws []word) []word {
	out := slices.Clone(ws)
	for i, a := range out {
		if a.named("--") {
			break
		}
		long, isLong := strings.CutPrefix(a.lit, "--")
		name, value, given := strings.Cut(long, "=")
		if !a.ok || !isLong || name == "" {
			continue
		}
		if full := o.option(name); full != "" && full != name {
			lit := "--" + full
			if given {
				lit += "=" + value
			}
			out[i] = word{lit: lit, ok: true, text: lit, head: lit, tail: lit}
		}
	}
	return out
}

// has reports whether ws, a git command's words, give the option short,
// among a cluster of short ones, or long, with or without a value, before
// any --. A zero short or empty long is none.
func (o gitOptions) has(ws []word, short byte, long string) bool {
	for _, a := range ws {
		switch name, _, _ := strings.Cut(strings.TrimPrefix(a.lit, "--"), "="); {
		case a.named("--"):
			return false
		case !a.ok:
		case strings.HasPrefix(a.lit, "--"):
			if long != "" && name == long {
				return true
			}
		case short != 0 && clusterHas(a.lit, short, o.valued):
			return true
		}
	}
	return false
}

// operands are ws's operands, the values of o's options left out.
func (o gitOptions) operands(ws []word) []word { return operandsPast(ws, o.valued, o.longValued()) }

// git notes what git writes of the work tree: a checkout or restore of a
// guarded file or of a folder that holds one, and a move of the work tree
// or of HEAD, which git tells; the plumbing that checks the index out, a
// patch, git rm and mv, and a clone into the settings' folder. A command
// it doesn't know may write every file git tracks.
func (r *reader) git(args []word) {
	sub, rest := gitCommand(args)
	o := gitCommandOptions[sub]
	rest = o.expanded(rest)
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
		r.pulled(o, rest)
	case "cherry-pick":
		r.picked(o, rest, func(x string) string { return x + "^.." + x })
	case "revert":
		r.picked(o, rest, func(x string) string { return x + ".." + x + "^" })
	case "apply":
		r.patchedBy(o, rest)
	case "checkout-index":
		if o.has(rest, 'a', "all") || o.has(rest, 0, "stdin") {
			r.restored()
		} else {
			r.pathspecs(o.operands(rest))
		}
	case "read-tree":
		if o.has(rest, 'u', "") {
			r.restored()
		}
	case "rm", "mv":
		if !o.has(rest, 0, "cached") {
			r.writer(sub, rest)
		}
	case "clean":
		r.cleaned(o, rest)
	case "clone":
		if ops := operands(rest); len(ops) > 1 && r.settingsFolder(ops[len(ops)-1]) {
			r.write(ops[len(ops)-1].text)
		}
	default:
		if !gitReadOnly[sub] {
			r.restored()
		}
	}
	r.gitMoved = r.gitMoved || !gitReadOnly[sub] || gitMovesHead[sub]
}

// previous is the commit git's - names: the branch checked out before.
var previous = word{lit: "@{-1}", ok: true, text: "@{-1}", head: "@{-1}", tail: "@{-1}"}

// withPrevious is ops led by the branch checked out before, where ws give
// git's -.
func withPrevious(ws, ops []word) []word {
	if slices.ContainsFunc(ws, func(a word) bool { return a.named("-") }) {
		return append([]word{previous}, ops...)
	}
	return ops
}

// checkout notes what git checkout writes: the paths after --, or after
// the commit it names; with a lone operand, the work tree moved to the
// commit it names, or the path, as git tells it; and with -f, the
// changes it discards.
func (r *reader) checkout(o gitOptions, ws []word) {
	if r.fromFile(o, ws) {
		return
	}
	if dd := slices.IndexFunc(ws, func(a word) bool { return a.named("--") }); dd >= 0 && dd+1 < len(ws) {
		r.pathspecs(ws[dd+1:])
		return
	}
	ops := withPrevious(ws, o.operands(ws))
	branches := o.has(ws, 'b', "") || o.has(ws, 'B', "") || o.has(ws, 't', "track") || o.has(ws, 0, "orphan") || o.has(ws, 0, "detach")
	switch {
	case len(ops) > 1:
		r.pathspecs(ops[1:])
	case len(ops) == 1 && (branches || ops[0].lit == previous.lit || ops[0].named("HEAD") || ops[0].named("@")):
		r.movedTo(ops[0])
	case len(ops) == 1 && !r.pathspecs(ops):
		r.askGit(GitQuestion{Kind: GitCheckout, Rev: ops[0].lit}, ops[0])
	}
	if o.has(ws, 'f', "force") {
		r.discarded()
	}
}

// switched notes what git switch writes: the work tree moved to the
// branch or start point it names, - the one before, none for a branch it
// makes where it stands, the whole tree for an orphan, which starts
// empty, and the changes it discards.
func (r *reader) switched(o gitOptions, ws []word) {
	if o.has(ws, 0, "orphan") {
		r.restored()
		return
	}
	if ops := withPrevious(ws, o.operands(ws)); len(ops) > 0 {
		r.movedTo(ops[0])
	}
	if o.has(ws, 'f', "force") || o.has(ws, 0, "discard-changes") {
		r.discarded()
	}
}

// restore notes what git restore writes of the work tree: the paths it
// names, all of them for a patch with none; nothing where it restores the
// index alone.
func (r *reader) restore(o gitOptions, ws []word) {
	if r.fromFile(o, ws) || o.has(ws, 'S', "staged") && !o.has(ws, 'W', "worktree") {
		return
	}
	ops := o.operands(ws)
	if len(ops) == 0 && o.has(ws, 'p', "patch") {
		r.restored()
		return
	}
	r.pathspecs(ops)
}

// reset notes what a hard, merge or keep reset writes: the work tree moved
// to the commit it names, and but for a keep, the changes it discards.
func (r *reader) reset(o gitOptions, ws []word) {
	discards := o.has(ws, 0, "hard") || o.has(ws, 0, "merge")
	if !discards && !o.has(ws, 0, "keep") {
		return
	}
	if ops := o.operands(ws); len(ops) > 0 {
		r.movedTo(ops[0])
	}
	if discards {
		r.discarded()
	}
}

// stash notes what git stash writes: a push takes the work tree's changes
// away, and with -u or -a, the files git doesn't track, or ignores too; an
// apply or pop puts a stash's back, its untracked files too, but for the
// one a push of the line made, which puts back what the line took away;
// and a branch checks out the commit the stash was made at, then puts it
// back.
func (r *reader) stash(o gitOptions, ws []word) {
	before := ws
	if dd := slices.IndexFunc(ws, func(a word) bool { return a.named("--") }); dd >= 0 {
		before = ws[:dd]
	}
	ops := o.operands(before)
	nth := func(i int) word {
		if i >= len(ops) {
			return word{lit: "stash@{0}", ok: true, text: "stash@{0}"}
		}
		if n := ops[i]; n.ok && n.lit != "" && strings.Trim(n.lit, "0123456789") == "" {
			lit := "stash@{" + n.lit + "}"
			return word{lit: lit, ok: true, text: lit}
		}
		return ops[i]
	}
	sub := "push"
	if len(ops) > 0 {
		sub = ops[0].text
	}
	switch sub {
	case "list", "show", "drop", "clear", "create", "store":
	case "apply", "pop":
		if s := nth(1); !r.gitStashed || !s.named("stash@{0}") {
			r.applied(s)
		}
	case "branch":
		s := nth(2)
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: "HEAD.." + s.lit + "^1"}, s)
		r.applied(s)
	default:
		r.discarded()
		if o.has(ws, 'u', "include-untracked") {
			r.askGit(GitQuestion{Kind: GitUntracked, Files: guardedFiles}, word{ok: true})
		}
		if o.has(ws, 'a', "all") {
			r.askGit(GitQuestion{Kind: GitOthers, Files: guardedFiles}, word{ok: true})
		}
		r.gitStashed = true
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
	r.askGit(GitQuestion{Kind: kind, Files: guardedFiles}, word{ok: true})
}

// applied notes the stash s names put back on the work tree: its changes,
// and the untracked files it took, where it took any.
func (r *reader) applied(s word) {
	r.askGit(GitQuestion{Kind: GitDiffers, Rev: s.lit + "^1.." + s.lit}, s)
	r.askGit(GitQuestion{Kind: GitTree, Rev: s.lit + "^3", Files: guardedFiles}, s)
}

// merged notes what git merge writes: what each commit it merges brings
// since it parted from HEAD, or the upstream branch's where it names none,
// and with --abort, the work tree put back as it was before.
func (r *reader) merged(o gitOptions, ws []word) {
	switch {
	case o.has(ws, 0, "abort"):
		r.restored()
	case o.has(ws, 0, "quit"), o.has(ws, 0, "continue"):
	default:
		r.across(o.operands(ws))
	}
}

// rebased notes what git rebase writes: what the commit it rebases onto
// brings since HEAD parted from it, or the upstream branch's where it
// names none; every file git tracks for any other rebase, or one it goes
// on with or abandons.
func (r *reader) rebased(o gitOptions, ws []word) {
	ops := o.operands(ws)
	switch {
	case o.has(ws, 0, "quit"), o.has(ws, 0, "edit-todo"), o.has(ws, 0, "show-current-patch"):
	case o.has(ws, 0, "abort"), o.has(ws, 0, "continue"), o.has(ws, 0, "skip"),
		o.has(ws, 0, "onto"), o.has(ws, 0, "root"), len(ops) > 1:
		r.restored()
	default:
		r.across(ops)
	}
}

// pulled notes what git pull writes: what the upstream branch brings since
// HEAD parted from it; every file git tracks where it names what to pull.
func (r *reader) pulled(o gitOptions, ws []word) {
	if len(o.operands(ws)) > 0 {
		r.restored()
		return
	}
	r.across(nil)
}

// across notes the work tree moved by what each of commits brings since
// HEAD parted from it, the upstream branch where there are none.
func (r *reader) across(commits []word) {
	if len(commits) == 0 {
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: "HEAD...@{u}"}, word{ok: true})
	}
	for _, c := range commits {
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: "HEAD..." + c.lit}, c)
	}
}

// picked notes what git cherry-pick or revert writes: what each commit it
// names brings, or takes away, as change gives its range; every file git
// tracks for a range of commits, a merge's, or a pick it goes on with or
// abandons.
func (r *reader) picked(o gitOptions, ws []word, change func(string) string) {
	switch {
	case o.has(ws, 0, "quit"):
		return
	case o.has(ws, 0, "abort"), o.has(ws, 0, "continue"), o.has(ws, 0, "skip"), o.has(ws, 'm', "mainline"):
		r.restored()
		return
	}
	for _, x := range o.operands(ws) {
		if x.ok && (strings.Contains(x.lit, "..") || strings.HasPrefix(x.lit, "^")) {
			r.restored()
			continue
		}
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: change(x.lit)}, x)
	}
}

// patchedBy notes what git apply writes: the files each patch it names
// touches, as git tells them, or any file, for a patch on stdin or paths
// its options change; none where it only reports, or writes the index
// alone.
func (r *reader) patchedBy(o gitOptions, ws []word) {
	reports := o.has(ws, 0, "check") || o.has(ws, 0, "stat") || o.has(ws, 0, "numstat") || o.has(ws, 0, "summary")
	if o.has(ws, 0, "cached") || reports && !o.has(ws, 0, "apply") {
		return
	}
	ops := o.operands(ws)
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
		r.askGit(GitQuestion{Kind: GitApplies, Rev: p.lit, Files: guardedFiles}, p)
	}
}

// movedTo notes the work tree moved from HEAD to the commit target names,
// which writes what differs between them.
func (r *reader) movedTo(target word) {
	if !target.named("HEAD") && !target.named("@") {
		r.askGit(GitQuestion{Kind: GitDiffers, Rev: "HEAD.." + target.lit}, target)
	}
}

// discarded notes the work tree's changes discarded.
func (r *reader) discarded() {
	r.askGit(GitQuestion{Kind: GitChanged, Rev: "HEAD"}, word{ok: true})
}

// askGit asks git q from each folder the command may run in, about the
// guarded files there. Where the hook can't place the command, git's
// words, by, are computed, the line sets where git finds its repo, or a
// git command of the line has moved the work tree or HEAD before it, it
// notes q's Files, by default every guarded file git tracks.
func (r *reader) askGit(q GitQuestion, by word) {
	if q.Files == nil {
		q.Files = restorable
	}
	if !by.ok || by.glob || r.gitAway || r.gitMoved {
		r.writeAll(q.Files)
		return
	}
	for _, d := range r.here() {
		if d == "" {
			r.writeAll(q.Files)
			continue
		}
		q.Dir, q.Specs = d, r.specs(d)
		r.ask(q)
	}
}

// specs are the pathspecs of the guarded files git is asked about from
// the folder d, each from the top of its work tree, case folded: the
// root's own, where d is in the root's work tree; else any terrace.hcl,
// and the settings of any folder named as Claude Code's.
func (r *reader) specs(d string) []string {
	if top := r.at.Top; r.at.Root != "" && top != "" && within(r.real(d), top) {
		rel := strings.TrimPrefix(strings.TrimPrefix(r.at.Root, top), "/")
		specs := make([]string, len(guardedFiles))
		for i, f := range guardedFiles {
			specs[i] = ":(top,icase)" + path.Join(rel, f)
		}
		return specs
	}
	return []string{":(top,glob,icase)**/" + repo.ConfigFile, ":(top,glob,icase)**/" + settingsDir + "/settings*.json"}
}

// fromFile notes every guarded file where git reads its pathspecs from a
// file, and reports whether it does.
func (r *reader) fromFile(o gitOptions, ws []word) bool {
	if !o.has(ws, 0, "pathspec-from-file") {
		return false
	}
	r.writeAll(guardedFiles)
	return true
}

// pathspecs notes the guarded files git pathspecs reach, and reports
// whether they reach any.
func (r *reader) pathspecs(specs []word) bool {
	reached := false
	for _, p := range specs {
		reached = r.pathspec(p) || reached
	}
	return reached
}

// pathspec notes the guarded files the pathspec p reaches, and reports
// whether it reaches any: one it names exactly, or one git tracks that it
// names or holds, from each folder the command may run in where the hook
// can tell, :/ from the top of the work tree; every guarded file git
// tracks for a pathspec of git's other magic, or a glob, which git
// matches itself.
func (r *reader) pathspec(p word) bool {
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
		reached = r.reaches(d, spec) || reached
	}
	return reached
}

// reaches notes the guarded files spec, a pathspec read from the folder d,
// reaches, and reports whether it reaches any: by its name where the hook
// can't resolve it.
func (r *reader) reaches(d string, spec word) bool {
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
	for _, f := range guardedFiles {
		full := r.at.Root + "/" + f
		if strings.EqualFold(full, real) || slices.Contains(restorable, f) && within(full, real) {
			r.write(f)
			reached = true
		}
	}
	return reached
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
func (r *reader) restored() { r.writeAll(restorable) }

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
