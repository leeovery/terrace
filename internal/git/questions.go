package git

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/runner"
)

// ErrAmbiguous is returned, wrapped, for a question naming a ref that
// names more than one, which git answers for one while a command may take
// another.
var ErrAmbiguous = errors.New("a name git reads as more than one ref")

// The questions terrace's hook asks git of a work tree before a command
// line runs. Each runs git with nothing of the person's that could run a
// program or move its answer: no fsmonitor, diff driver or textconv, no
// rename detection, and no index refreshed on the way. Paths are given as
// pathspecs, and named from the top of the work tree.

// Differs are the files of specs that differ across rng, a revision range,
// which a move across it writes.
func (c Client) Differs(ctx context.Context, dir, rng string, specs []string) ([]string, error) {
	return c.paths(ctx, dir, slices.Concat([]string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff",
		"--no-textconv", "--end-of-options", rng, "--"}, specs))
}

// Changed are the files of specs the work tree changes from the commit
// rev, which a move that discards its changes writes.
func (c Client) Changed(ctx context.Context, dir, rev string, specs []string) ([]string, error) {
	return c.paths(ctx, dir, slices.Concat([]string{"diff-index", "--name-only", "-z", "--no-renames",
		"--end-of-options", rev, "--"}, specs))
}

// Untracked are the files of specs git neither tracks nor ignores.
func (c Client) Untracked(ctx context.Context, dir string, specs []string) ([]string, error) {
	return c.paths(ctx, dir, slices.Concat([]string{"ls-files", "-z", "--full-name", "--others", "--exclude-standard", "--"}, specs))
}

// Others are the files of specs git doesn't track, those it ignores too.
func (c Client) Others(ctx context.Context, dir string, specs []string) ([]string, error) {
	return c.paths(ctx, dir, slices.Concat([]string{"ls-files", "-z", "--full-name", "--others", "--"}, specs))
}

// Tree are the files of specs the commit rev holds, compared with no
// commit at all, as a commit with no parent is: a stash's untracked files.
func (c Client) Tree(ctx context.Context, dir, rev string, specs []string) ([]string, error) {
	return c.paths(ctx, dir, slices.Concat([]string{"diff-tree", "-r", "--root", "--no-commit-id", "--name-only", "-z",
		"--no-renames", "--end-of-options", rev, "--"}, specs))
}

// IsCommit reports whether rev names a commit.
func (c Client) IsCommit(ctx context.Context, dir, rev string) (bool, error) {
	out, err := c.question(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if e, ok := errors.AsType[*Error](err); ok && e.Stderr == "" && exitedWith(e, 1) {
		return false, nil
	}
	return len(bytes.TrimSpace(out)) > 0, err
}

// Tracks reports whether git tracks a file the pathspec spec names.
func (c Client) Tracks(ctx context.Context, dir, spec string) (bool, error) {
	names, err := c.paths(ctx, dir, []string{"ls-files", "-z", "--", spec})
	return len(names) > 0, err
}

// Applies are the files the patch file patch touches, as git apply reads
// them, by their paths from the top of the work tree. git names a file by
// the name the patch leaves it, so a rename's source is the name its
// reverse leaves.
func (c Client) Applies(ctx context.Context, dir, patch string) ([]string, error) {
	var paths []string
	for _, way := range [][]string{nil, {"--reverse"}} {
		out, err := c.question(ctx, dir, slices.Concat([]string{"apply", "--numstat", "-z"}, way, []string{"--", patch})...)
		if err != nil {
			return nil, err
		}
		for _, p := range parseNumstat(out) {
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	return paths, nil
}

// parseNumstat reads apply --numstat -z: an entry each, its counts and a
// tab apiece, then its path.
func parseNumstat(out []byte) []string {
	var paths []string
	for entry := range strings.SplitSeq(string(out), "\x00") {
		if fields := strings.SplitN(entry, "\t", 3); len(fields) == 3 && fields[2] != "" {
			paths = append(paths, fields[2])
		}
	}
	return paths
}

// paths are the paths a question prints, each ended by a NUL.
func (c Client) paths(ctx context.Context, dir string, args []string) ([]string, error) {
	out, err := c.question(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	var names []string
	for name := range strings.SplitSeq(string(out), "\x00") {
		if name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// question runs a question in dir: git's warning of an ambiguous name is
// a failure.
func (c Client) question(ctx context.Context, dir string, args ...string) ([]byte, error) {
	args = slices.Concat([]string{"--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.warnAmbiguousRefs=true"}, args)
	res, err := c.Runner.Run(ctx, runner.Command{Dir: dir, Env: c.env(), Name: "git", Args: args})
	switch {
	case err != nil:
		return nil, failed(dir, args, res, err)
	case bytes.Contains(res.Stderr, []byte("is ambiguous")):
		return nil, &Error{Dir: dir, Args: args, Stderr: string(res.Stderr), Err: ErrAmbiguous}
	}
	return res.Stdout, nil
}

// exitedWith reports whether e is git exiting by itself with status code.
func exitedWith(e *Error, code int) bool {
	exit, ok := errors.AsType[*runner.ExitError](e.Err)
	return ok && exit.Code == code
}
