// Package git asks git about the work tree a folder is in: its top, its
// common git folder, its remotes, the work trees and submodules it holds, and
// its default branch.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/runner"
)

// ErrNotRepository is returned, wrapped, for a folder in no git work tree.
var ErrNotRepository = errors.New("not in a git work tree")

// ErrNoWorkTree is returned, wrapped, for a folder git finds a repo at but
// no work tree: inside a bare repo, or inside a git folder.
var ErrNoWorkTree = errors.New("in a git folder, not a work tree")

// ErrBrokenRepository is returned, wrapped, for a folder whose .git file
// points at no repo.
var ErrBrokenRepository = errors.New("its .git points at no repo")

// ErrNotInstalled is returned, wrapped, when git isn't on the PATH.
var ErrNotInstalled = errors.New("git isn't on the PATH; install git")

// Runner runs a command, as runner.Exec does.
type Runner interface {
	Run(ctx context.Context, cmd runner.Command) (runner.Result, error)
}

// Client runs git through Runner.
type Client struct {
	Runner Runner
	// Environ is terrace's own environment, as os.Environ gives it. git
	// sees only what it needs of it: nothing that could point it at another
	// repo, as GIT_DIR or GIT_CEILING_DIRECTORIES would.
	Environ []string
}

// passed are the variables git keeps from Environ: where to find itself and
// the person's config, whose url.<base>.insteadOf rewrites a remote's URL.
func passed() []string {
	return []string{
		"PATH", "HOME", "XDG_CONFIG_HOME",
		"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
	}
}

// env is git's whole environment, the same for every call.
func (c Client) env() []string {
	return childenv.With(childenv.Only(c.Environ, passed()...), "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
}

// Error is a git call that failed: where it ran, what git said, and the
// run's error.
type Error struct {
	Dir    string
	Args   []string
	Stderr string
	Err    error
	class  error
}

// Error names the call, the folder it ran in, and what git said.
func (e *Error) Error() string {
	said := strings.TrimSpace(e.Stderr)
	if said == "" {
		said = e.Err.Error()
	}
	return fmt.Sprintf("git %s in %s: %s", strings.Join(e.Args, " "), e.Dir, said)
}

// Unwrap gives the class git's stderr was read as, where there is one, and
// the run's own error.
func (e *Error) Unwrap() []error {
	if e.class == nil {
		return []error{e.Err}
	}
	return []error{e.class, e.Err}
}

// TopLevel is the top of the work tree holding dir. A dir in no work tree
// is ErrNotRepository.
func (c Client) TopLevel(ctx context.Context, dir string) (string, error) {
	return c.line(ctx, dir, "rev-parse", "--show-toplevel")
}

// CommonDir is the git folder every worktree of dir's repo shares, as an
// absolute path.
func (c Client) CommonDir(ctx context.Context, dir string) (string, error) {
	return c.line(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
}

// GitDir is the git folder of the work tree holding dir, as an absolute
// path: .git at its top, or a linked worktree's own folder in the common
// one.
func (c Client) GitDir(ctx context.Context, dir string) (string, error) {
	return c.line(ctx, dir, "rev-parse", "--absolute-git-dir")
}

// Remote is one of a repo's remotes, with the URL git fetches from, after
// any url.<base>.insteadOf rewriting.
type Remote struct {
	Name string
	URL  string
}

// Remotes are dir's repo's remotes, in the order git lists them.
func (c Client) Remotes(ctx context.Context, dir string) ([]Remote, error) {
	out, err := c.run(ctx, dir, "remote", "-v")
	if err != nil {
		return nil, err
	}
	return parseRemotes(out), nil
}

// parseRemotes reads remote -v: a line per remote and direction, the name, a
// tab, the URL, which may hold spaces, and " (fetch)" or " (push)".
func parseRemotes(out []byte) []Remote {
	var remotes []Remote
	for line := range strings.Lines(string(out)) {
		name, rest, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		url, fetch := strings.CutSuffix(rest, " (fetch)")
		if ok && fetch && name != "" && url != "" {
			remotes = append(remotes, Remote{Name: name, URL: url})
		}
	}
	return remotes
}

// WorkTrees are the work trees of dir's repo, by their absolute paths, as
// git lists them: the main one, then each linked one.
func (c Client) WorkTrees(ctx context.Context, dir string) ([]string, error) {
	out, err := c.run(ctx, dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return parseWorkTrees(out), nil
}

// parseWorkTrees reads worktree list --porcelain -z: each attribute ends in
// a NUL, a work tree's first naming its path.
func parseWorkTrees(out []byte) []string {
	var trees []string
	for field := range strings.SplitSeq(string(out), "\x00") {
		if p, ok := strings.CutPrefix(field, "worktree "); ok && p != "" {
			trees = append(trees, p)
		}
	}
	return trees
}

// Submodules are the submodules of dir's repo, checked out or not, by
// their absolute paths. dir is the top of the repo's work tree, which git
// names them from.
func (c Client) Submodules(ctx context.Context, dir string) ([]string, error) {
	out, err := c.run(ctx, dir, "submodule", "status")
	if err != nil {
		return nil, err
	}
	paths := parseSubmodules(out)
	for i, p := range paths {
		paths[i] = filepath.Join(dir, filepath.FromSlash(p))
	}
	return paths, nil
}

// parseSubmodules reads submodule status: a line per submodule, a state
// character, the commit, a space, the path, then " (" and what describe
// names the commit by, where it names it. A path that itself ends in a
// parenthesis after a space reads without it.
func parseSubmodules(out []byte) []string {
	var paths []string
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSuffix(line, "\n")
		if len(line) < 2 {
			continue
		}
		_, p, ok := strings.Cut(line[1:], " ")
		if i := strings.LastIndex(p, " ("); i >= 0 && strings.HasSuffix(p, ")") {
			p = p[:i]
		}
		if ok && p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// DefaultBranch is the default branch of dir's repo, found as Terragrunt's
// --filter-affected finds it: the branch origin's HEAD names, else the
// person's init.defaultBranch, else main.
func (c Client) DefaultBranch(ctx context.Context, dir string) (string, error) {
	// The ref whole, not --short, which gives remotes/origin/<branch> where
	// a local branch is named origin/<branch>.
	ref, err := c.optional(ctx, dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", err
	}
	if branch, ok := strings.CutPrefix(ref, "refs/remotes/origin/"); ok && branch != "" {
		return branch, nil
	}
	branch, err := c.optional(ctx, dir, "config", "--get", "init.defaultBranch")
	if err != nil || branch != "" {
		return branch, err
	}
	return "main", nil
}

// optional is the one line a call prints, or none where git exits 1 for
// what it's asked having no value: a ref that isn't symbolic, or config
// that isn't set.
func (c Client) optional(ctx context.Context, dir string, args ...string) (string, error) {
	line, err := c.line(ctx, dir, args...)
	if exit, ok := errors.AsType[*runner.ExitError](err); ok && exit.Code == 1 {
		return "", nil
	}
	return line, err
}

// line is the one line a call prints, as printed: a path may end in a space.
func (c Client) line(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := c.run(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

// run is every git call: git's environment pinned, and its failure read.
func (c Client) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	res, err := c.Runner.Run(ctx, runner.Command{
		Dir:  dir,
		Env:  c.env(),
		Name: "git",
		Args: args,
	})
	if err != nil {
		return nil, failed(dir, args, res, err)
	}
	return res.Stdout, nil
}

// failed reads git's stderr into the class a caller branches on.
func failed(dir string, args []string, res runner.Result, err error) *Error {
	e := &Error{Dir: dir, Args: args, Stderr: string(res.Stderr), Err: err}
	switch {
	case errors.Is(err, runner.ErrNotFound):
		e.class = ErrNotInstalled
	// Only the search finding no work tree above dir.
	case bytes.Contains(res.Stderr, []byte("not a git repository (or any ")):
		e.class = ErrNotRepository
	case bytes.Contains(res.Stderr, []byte("must be run in a work tree")):
		e.class = ErrNoWorkTree
	case bytes.Contains(res.Stderr, []byte("gitfile does not point to a valid repository")),
		bytes.Contains(res.Stderr, []byte("invalid gitfile format")),
		bytes.Contains(res.Stderr, []byte("no path in gitfile")):
		e.class = ErrBrokenRepository
	}
	return e
}
