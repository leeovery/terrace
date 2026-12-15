// Package git asks git about the work tree a folder is in: its top, its
// common git folder, its remotes, the work trees and other repos it holds,
// the folders it doesn't track or ignores, and the files that differ
// between commits.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/runner"
)

// ErrNotRepository is returned, wrapped, for a folder in no git work tree.
var ErrNotRepository = errors.New("not in a git work tree")

// ErrNoFolder is returned, wrapped, for a folder that doesn't exist, where
// git can't run.
var ErrNoFolder = errors.New("no such folder")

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

// Tops are the top of the work tree holding dir, and the git folder every
// worktree of its repo shares, as an absolute path, both from one call. A
// dir in no work tree is ErrNotRepository.
func (c Client) Tops(ctx context.Context, dir string) (top, common string, err error) {
	out, err := c.line(ctx, dir, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	top, common, ok := strings.Cut(out, "\n")
	if !ok {
		return "", "", &Error{Dir: dir, Args: []string{"rev-parse"}, Err: fmt.Errorf("git printed %q, not a top and a git folder", out)}
	}
	return top, common, nil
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

// UntrackedFolders are the folders of dir's work tree git lists untracked,
// by their absolute paths: git lists each untracked file, but stops at a
// repo of its own, which it lists as a folder, however deep in untracked
// folders it lies. dir is the top of the work tree, which git names them
// from.
func (c Client) UntrackedFolders(ctx context.Context, dir string) ([]string, error) {
	return c.folders(ctx, dir, "--exclude-standard")
}

// IgnoredFolders are the folders of dir's work tree git lists ignored, by
// their absolute paths: a folder wholly ignored, or holding only what's
// ignored, is one, which git doesn't look inside, so a repo inside it isn't
// listed apart. dir is the top of the work tree, which git names them from.
func (c Client) IgnoredFolders(ctx context.Context, dir string) ([]string, error) {
	return c.folders(ctx, dir, "--ignored", "--exclude-standard", "--directory")
}

// FilesNamed are the files called name, in any case, as macOS finds them,
// in dir's folder or below it, in its work tree, that git tracks or would
// track, ignored ones left out, by their absolute paths: git stops at a
// repo of its own, so none in another work tree is among them.
func (c Client) FilesNamed(ctx context.Context, dir, name string) ([]string, error) {
	out, err := c.run(ctx, dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--", ":(glob,icase)**/"+name)
	if err != nil {
		return nil, err
	}
	var files []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if entry != "" {
			files = append(files, filepath.Join(dir, filepath.FromSlash(entry)))
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// folders are the folders ls-files --others lists in dir with which, by
// their absolute paths.
func (c Client) folders(ctx context.Context, dir string, which ...string) ([]string, error) {
	out, err := c.run(ctx, dir, slices.Concat([]string{"ls-files", "-z", "--others"}, which)...)
	if err != nil {
		return nil, err
	}
	folders := parseFolders(out)
	for i, f := range folders {
		folders[i] = filepath.Join(dir, filepath.FromSlash(f))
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
	case errors.Is(err, runner.ErrNotStarted) && errors.Is(err, fs.ErrNotExist):
		e.class = ErrNoFolder
	// Only the search finding no work tree above dir; or git diff, finding
	// none, taking its words as two paths to compare, which they aren't.
	case bytes.Contains(res.Stderr, []byte("not a git repository (or any ")),
		bytes.Contains(res.Stderr, []byte("usage: git diff --no-index")):
		e.class = ErrNotRepository
	}
	return e
}
