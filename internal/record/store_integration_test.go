//go:build integration

package record_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
)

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
	env := gittest.Env(t)
	return clones{git: gittest.Client(env), env: env, base: gittest.TempDir(t), stateDir: t.TempDir(), clk: newClock()}
}

// init makes an empty repo named name, and is its folder.
func (c clones) init(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(c.base, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gittest.Run(t, c.env, dir, "init", "-q")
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
		gittest.Run(t, c.env, dir, "remote", "add", "origin", remote)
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
	gittest.Run(t, c.env, main, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
	worktree := filepath.Join(c.base, "infra-feature")
	gittest.Run(t, c.env, main, "worktree", "add", "-q", worktree)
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
