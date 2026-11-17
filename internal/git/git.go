// Package git asks git about the work tree a folder is in: its top, its
// common git folder and its remotes.
package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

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
	var remotes []Remote
	lines := bufio.NewScanner(bytes.NewReader(out))
	for lines.Scan() {
		name, rest, ok := strings.Cut(lines.Text(), "\t")
		url, kind, found := strings.Cut(rest, " ")
		if ok && found && kind == "(fetch)" {
			remotes = append(remotes, Remote{Name: name, URL: url})
		}
	}
	return remotes, nil
}

func (c Client) line(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := c.run(ctx, dir, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// run is every git call: git's surroundings pinned, and its failure read.
func (c Client) run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	res, err := c.Runner.Run(ctx, runner.Command{
		Dir:  dir,
		Env:  []string{"LC_ALL=C", "GIT_TERMINAL_PROMPT=0"},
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
	// Only the search finding no work tree above dir: a work tree whose git
	// folder is broken says "not a git repository: <path>" or "gitfile does
	// not point to a valid repository", and is an error.
	case bytes.Contains(res.Stderr, []byte("not a git repository (or any ")):
		e.class = ErrNotRepository
	}
	return e
}
