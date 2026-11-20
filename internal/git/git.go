// Package git asks git about the work tree a folder is in: its top, its
// common git folder, its remotes, the work trees and other repos it holds,
// and its default branch.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/runner"
)

// ErrNotRepository is returned, wrapped, for a folder in no git work tree.
var ErrNotRepository = errors.New("not in a git work tree")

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

// Error names the call, the folder it ran in, and what git said, then
// each error joined in the run's error, a line apiece, but the runner's
// exit where git exited by itself, which its words explain: a signal's
// end is kept. Where git said nothing, the run's error is given whole.
func (e *Error) Error() string {
	call := fmt.Sprintf("git %s in %s: ", strings.Join(e.Args, " "), e.Dir)
	said := strings.TrimSpace(e.Stderr)
	if said == "" {
		return call + e.Err.Error()
	}
	return call + strings.Join(append([]string{said}, runner.BesideExit(e.Err)...), "\n")
}

// Unwrap gives the class git's stderr was read as, where there is one, and
// the run's own error.
func (e *Error) Unwrap() []error {
	if e.class == nil {
		return []error{e.Err}
	}
	return []error{e.class, e.Err}
}

// Exited reports whether git ran and exited with a status other than 0, as
// against never starting.
func (e *Error) Exited() bool {
	_, ok := errors.AsType[*runner.ExitError](e.Err)
	return ok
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

// Gitlinks are the other repos dir's work tree holds, by their absolute
// paths, as its index records them: each submodule, checked out or not,
// and a checkout added with no .gitmodules entry. dir is the top of the
// work tree, which git names them from.
func (c Client) Gitlinks(ctx context.Context, dir string) ([]string, error) {
	out, err := c.run(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	paths := parseGitlinks(out)
	for i, p := range paths {
		paths[i] = filepath.Join(dir, filepath.FromSlash(p))
	}
	return paths, nil
}

// gitlinkMode is the mode git's index records a gitlink by.
const gitlinkMode = "160000"

// parseGitlinks reads ls-files --stage -z: an entry each, its mode, object
// and stage, a tab, then its path whole, which may hold a newline. A path
// in conflict is listed once for each of its stages, read once.
func parseGitlinks(out []byte) []string {
	var paths []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		meta, p, ok := strings.Cut(entry, "\t")
		mode, _, _ := strings.Cut(meta, " ")
		if ok && mode == gitlinkMode && p != "" && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// UntrackedFolders are the folders of dir's work tree git lists untracked
// or ignored, by their absolute paths, each a folder git doesn't look
// inside. Untracked, git lists each file but stops at a repo of its own,
// which it lists as a folder, however deep in untracked folders it lies.
// Ignored, it lists a folder wholly ignored as one, without looking
// inside, so a repo inside it isn't listed apart. dir is the top of the
// work tree, which git names them from.
func (c Client) UntrackedFolders(ctx context.Context, dir string) ([]string, error) {
	var folders []string
	for _, which := range [][]string{{"--exclude-standard"}, {"--ignored", "--exclude-standard", "--directory"}} {
		out, err := c.run(ctx, dir, slices.Concat([]string{"ls-files", "-z", "--others"}, which)...)
		if err != nil {
			return nil, err
		}
		for _, f := range parseFolders(out) {
			if p := filepath.Join(dir, filepath.FromSlash(f)); !slices.Contains(folders, p) {
				folders = append(folders, p)
			}
		}
	}
	return folders, nil
}

// parseFolders reads ls-files --others -z: an entry each, a folder ending
// in a slash, a file not.
func parseFolders(out []byte) []string {
	var folders []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if f, ok := strings.CutSuffix(entry, "/"); ok && f != "" {
			folders = append(folders, f)
		}
	}
	return folders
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
	}
	return e
}
