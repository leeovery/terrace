//go:build integration

package record_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
)

// realGit is git as terrace runs it, with a home and config of the test's
// own, so the person's git config can't reach it.
func realGit(t *testing.T) (git.Client, []string) {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=" + global, "GIT_CONFIG_NOSYSTEM=1"}
	return git.Client{Runner: runner.Exec{}, Environ: env}, env
}

func gitIn(t *testing.T, env []string, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// clones is a folder of clones of one repo, run as terrace runs them, and a
// state folder they share.
type clones struct {
	git      git.Client
	env      []string
	base     string
	stateDir string
	clk      *clock
}

func newClones(t *testing.T) clones {
	t.Helper()
	g, env := realGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return clones{git: g, env: env, base: base, stateDir: t.TempDir(), clk: newClock()}
}

// init makes an empty repo named name, and is its folder.
func (c clones) init(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(c.base, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, c.env, dir, "init", "-q")
	return dir
}

// store opens the store of the repo at dir, as terrace finds it.
func (c clones) store(t *testing.T, dir string) *record.Store {
	t.Helper()
	f := repo.Finder{Git: c.git, Stop: c.base}
	r, err := f.Find(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := f.Identity(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	s, err := record.Open(record.Config{Dir: c.stateDir, Identity: id, Now: c.clk.Now, Host: here, LongestPlanExpiry: longest})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// 10.S2: SSH and HTTPS clones of one repo see the same runs.
func TestRealGitSSHAndHTTPSClonesShareTheirRuns(t *testing.T) {
	c := newClones(t)
	clone := func(name, remote string) *record.Store {
		dir := c.init(t, name)
		gitIn(t, c.env, dir, "remote", "add", "origin", remote)
		return c.store(t, dir)
	}
	ssh := clone("ssh", "git@github.com:acme/infra.git")
	https := clone("https", "https://github.com/acme/infra")
	run := startRun(t, ssh, apply(api))

	if _, err := https.Run(run.Code()); err != nil {
		t.Errorf("the HTTPS clone's Run(%s) error = %v, want the SSH clone's run", run.Code(), err)
	}
}

// 4.S4, 10.S1: a run waiting in one worktree is listed from a second
// worktree of the same repo, and refuses an overlapping apply from it.
func TestRealGitWorktreeSeesTheRunsOfAnother(t *testing.T) {
	c := newClones(t)
	main := c.init(t, "infra")
	gitIn(t, c.env, main, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
	worktree := filepath.Join(c.base, "infra-feature")
	gitIn(t, c.env, main, "worktree", "add", "-q", worktree)
	waiting := waitingRun(t, c.store(t, main), seam.NeedClick, api, database)
	second := c.store(t, worktree)

	runs, err := second.List(t.Context())
	if err != nil || len(runs) != 1 || runs[0].Code != waiting.Code() {
		t.Errorf("List() from the second worktree = %v, %v, want %s", runs, err, waiting.Code())
	}
	_, _, err = second.Start(t.Context(), apply(database), record.Facts{}, nil)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != waiting.Code() {
		t.Errorf("Start() from the second worktree error = %v, want an overlap naming %s", err, waiting.Code())
	}
}
