package record_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestStateDir(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want string
	}{
		{"XDG_STATE_HOME", map[string]string{"XDG_STATE_HOME": "/srv/state", "HOME": "/home/acme"}, "/srv/state/terrace"},
		{"the XDG default", map[string]string{"HOME": "/home/acme"}, "/home/acme/.local/state/terrace"},
		{"a relative XDG_STATE_HOME is ignored", map[string]string{"XDG_STATE_HOME": "state", "HOME": "/home/acme"},
			"/home/acme/.local/state/terrace"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := record.StateDir(env(tt.vars))
			if err != nil || got != tt.want {
				t.Errorf("StateDir(%v) = %q, %v, want %q", tt.vars, got, err, tt.want)
			}
		})
	}
}

func TestStateDirNeedsAHome(t *testing.T) {
	if got, err := record.StateDir(env(nil)); err == nil {
		t.Errorf("StateDir() with no HOME = %q, want an error", got)
	}
}

func TestOpenNamesTheRepoFolderReadablyAndApart(t *testing.T) {
	dir := t.TempDir()
	open := func(id string) string {
		s, err := record.Open(record.Config{Dir: dir, Identity: id})
		if err != nil {
			t.Fatalf("Open(%q) error = %v", id, err)
		}
		return filepath.Base(s.Dir())
	}

	infra := open("github.com/acme/infra")
	upper := open("github.com/acme/Infra")
	local := open("/home/acme/infra")

	if !strings.HasPrefix(infra, "github.com-acme-infra-") {
		t.Errorf("folder of github.com/acme/infra = %q, want it to start github.com-acme-infra-", infra)
	}
	if !strings.HasPrefix(local, "home-acme-infra-") {
		t.Errorf("folder of /home/acme/infra = %q, want it to start home-acme-infra-", local)
	}
	if infra == upper {
		t.Errorf("identities that differ in case share folder %q, want two", infra)
	}
}

func TestOpenRefusesAFolderAnotherRepoHolds(t *testing.T) {
	dir := t.TempDir()
	s, err := record.Open(record.Config{Dir: dir, Identity: identity})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "identity"), []byte("github.com/acme/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := record.Open(record.Config{Dir: dir, Identity: identity}); err == nil {
		t.Error("Open() of a folder holding another repo's runs error = nil, want an error")
	}
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

// 10.S3: an applied run's folder and files are the user's alone, and its plan
// files are gone.
func TestARecordIsReadableByTheUserAlone(t *testing.T) {
	clk := newClock()
	stateDir := filepath.Join(t.TempDir(), "terrace")
	s := openStoreIn(t, stateDir, clk)
	run := startRun(t, s, apply(api))
	if _, err := run.PlanFile(1, api); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	if err := run.SavePlanJSON(1, api, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	log, err := run.LogFile()
	if err != nil {
		t.Fatal(err)
	}
	_ = log.Close()
	if _, err := run.Approve(seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.UnitApplied{Unit: api, Round: 1}, finished(seam.StateDone))

	err = filepath.WalkDir(stateDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}
		if got := mode(t, path); got != want {
			t.Errorf("%s has mode %v, want %v", path, got, want)
		}
		if strings.HasSuffix(path, ".tfplan") {
			t.Errorf("plan file %s kept after the apply, want it gone", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenTightensALooseFolder(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "terrace")
	s := openStoreIn(t, stateDir, newClock())
	for _, dir := range []string{stateDir, s.Dir()} {
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	openStoreIn(t, stateDir, newClock())

	for _, dir := range []string{stateDir, s.Dir()} {
		if got := mode(t, dir); got != 0o700 {
			t.Errorf("%s has mode %v after Open, want 0700", dir, got)
		}
	}
}

// isolateGit keeps the user's git config out of the test's git commands.
func isolateGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// identityOf is the identity of the repo at dir, a fresh git repo with
// remote origin, where remote isn't empty.
func identityOf(t *testing.T, dir string) string {
	t.Helper()
	r, err := repo.Find(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func clone(t *testing.T, remote string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "remote", "add", "origin", remote)
	return dir
}

// 10.S2: SSH and HTTPS clones of one repo see the same runs.
func TestSSHAndHTTPSClonesShareTheirRuns(t *testing.T) {
	isolateGit(t)
	stateDir := t.TempDir()
	clk := newClock()
	ssh, err := record.Open(record.Config{
		Dir: stateDir, Identity: identityOf(t, clone(t, "git@github.com:acme/infra.git")), Now: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	https, err := record.Open(record.Config{
		Dir: stateDir, Identity: identityOf(t, clone(t, "https://github.com/acme/infra")), Now: clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := startRun(t, ssh, apply(api))

	if _, err := https.Run(run.Code()); err != nil {
		t.Errorf("the HTTPS clone's Run(%s) error = %v, want the SSH clone's run", run.Code(), err)
	}
}

// 4.S4: an apply waiting in one worktree refuses an overlapping apply from a
// second worktree of the same repo.
func TestAWorktreeSeesTheRunsOfAnother(t *testing.T) {
	isolateGit(t)
	main := filepath.Join(t.TempDir(), "infra")
	if err := os.Mkdir(main, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, main, "init", "-q")
	git(t, main, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
	worktree := filepath.Join(filepath.Dir(main), "infra-feature")
	git(t, main, "worktree", "add", "-q", worktree)
	stateDir, clk := t.TempDir(), newClock()
	first, err := record.Open(record.Config{Dir: stateDir, Identity: identityOf(t, main), Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	second, err := record.Open(record.Config{Dir: stateDir, Identity: identityOf(t, worktree), Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitingRun(t, first, seam.NeedClick, api, database)

	_, _, err = second.Start(apply(database), record.Facts{})

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != waiting.Code() {
		t.Errorf("Start() from the second worktree error = %v, want an overlap naming %s", err, waiting.Code())
	}
}

func TestRunRefusesACodeNoKeptRunHas(t *testing.T) {
	s := openStore(t, newClock())
	for _, code := range []string{"k7f2", "nope", "K7F2"} {
		_, err := s.Run(code)
		if kind, _ := errkind.Of(err); kind != errkind.NotFound {
			t.Errorf("Run(%q) error = %v, want kind not_found", code, err)
		}
	}
}
