package launch_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// estate is the tests' terrace.hcl: production needs a person and names a
// profile per phase, the delete sign-in among them; staging applies freely
// and names no delete sign-in.
const estate = `
tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "staging" {
  match         = ["*/staging/**"]
  apply         = "allow"
  destroy       = "allow"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
parallelism  = 4
`

var (
	prodVPC    = path("acme-prod/production/vpc")
	stagingVPC = path("acme-staging/staging/vpc")
)

// The estate's accounts, by their folders, and the IDs their guard files
// expect.
var accountIDs = map[string]account.ID{"acme-prod": "111122223333", "acme-staging": "444455556666"}

// here is the machine the tests' runs start on.
var here = seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}

// world is an estate of two accounts on disk, in a git work tree of a fake
// git, with a scripted Terragrunt and cloud, a state folder of its own, and
// a Detacher that holds what it's handed.
type world struct {
	t       *testing.T
	root    string
	state   string
	tg      *terragrunttest.Fake
	cloud   *cloudtest.Fake
	detach  *fakeDetacher
	environ []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	base, err := repo.Physical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "infra")
	for _, u := range []unit.Path{prodVPC, stagingVPC} {
		mkdir(t, filepath.Join(root, filepath.FromSlash(u.String())))
	}
	for folder, id := range accountIDs {
		write(t, filepath.Join(root, folder, "account.hcl"), fmt.Sprintf("locals {\n  account_id = %q\n}\n", id))
	}
	write(t, filepath.Join(root, repo.ConfigFile), estate)
	w := &world{
		t:       t,
		root:    root,
		state:   filepath.Join(base, "state"),
		tg:      terragrunttest.New(),
		cloud:   cloudtest.New(),
		detach:  &fakeDetacher{t: t},
		environ: []string{"PATH=/usr/bin:/bin", "HOME=" + base},
	}
	for folder, id := range accountIDs {
		for _, p := range []string{folder, folder + "-apply"} {
			w.cloud.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials(config.ProfileName(p)), Account: id})
		}
	}
	return w
}

func (w *world) launcher() launch.Launcher {
	return launch.Launcher{
		Starter: start.Starter{
			Finder:     repo.Finder{Git: fakeGit{top: w.root}, Stop: filepath.Dir(w.root)},
			Terragrunt: w.tg,
			Cloud:      w.cloud,
			Environ:    w.environ,
			Records:    record.Config{Dir: w.state, Host: here},
		},
		Profiles: w.cloud,
		Detacher: w.detach,
		Self:     "/usr/local/bin/terrace",
		Environ:  w.environ,
	}
}

// launch launches a run of verb over u, as the agent.
func (w *world) launch(verb config.Verb, u unit.Path) record.RunState {
	w.t.Helper()
	w.tg.SetDiscovery(discovered(u), nil)
	st, err := w.launcher().Launch(w.t.Context(), start.Input{Verb: verb, Target: u.String(), Cwd: w.root, By: seam.ByAgent})
	if err != nil {
		w.t.Fatalf("Launch(%s %s) error = %v", verb, u, err)
	}
	return st
}

// store opens the world's records.
func (w *world) store() *record.Store {
	w.t.Helper()
	s, err := record.Open(record.Config{
		Dir: w.state, Identity: repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host: here, LongestPlanExpiry: time.Hour,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *world) run(code seam.Code) *record.Run {
	w.t.Helper()
	r, err := w.store().Run(code)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
}

// discovered is a discovery of units.
func discovered(units ...unit.Path) terragrunt.Discovery {
	d := terragrunt.Discovery{}
	for _, u := range units {
		d.Units = append(d.Units, terragrunt.Unit{Path: u})
	}
	return d
}

// openStray is a file of the test's own, by its descriptor, open on
// something other than a run's lease.
func openStray(t *testing.T) uintptr {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stray"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f.Fd()
}

// fakeDetacher keeps what it's asked to start, and, as the run's process
// would, a copy of the lease it's handed, until the test releases it.
type fakeDetacher struct {
	t     *testing.T
	asked []runner.Detached
	// lease is the copy of the lease it keeps, and leaseFile what it's open
	// on.
	lease     uintptr
	leaseFile os.FileInfo
	held      bool
	stderr    string
	err       error
	// uncancellable is whether the context it was last handed can't be
	// cancelled.
	uncancellable bool
}

func (d *fakeDetacher) Detach(ctx context.Context, det runner.Detached) (runner.Started, error) {
	d.asked = append(d.asked, det)
	d.uncancellable = ctx.Done() == nil
	if d.err != nil {
		return runner.Started{}, d.err
	}
	d.stderr = det.Stderr.Name()
	info, err := det.Files[0].Stat()
	if err != nil {
		d.t.Fatal(err)
	}
	fd, err := syscall.Dup(int(det.Files[0].Fd()))
	if err != nil {
		d.t.Fatal(err)
	}
	d.lease, d.leaseFile, d.held = uintptr(fd), info, true
	d.t.Cleanup(d.release)
	return runner.Started{Pid: 4242, Group: 4242}, nil
}

// release closes the copy of the lease it keeps, as the run's process
// exiting would, once.
func (d *fakeDetacher) release() {
	if d.held {
		d.held = false
		_ = syscall.Close(int(d.lease)) // a lock's file holds nothing to lose
	}
}

// fakeGit places folders in the one work tree it holds, whose remote is
// the estate's.
type fakeGit struct {
	top string
}

func (g fakeGit) TopLevel(_ context.Context, dir string) (string, error) {
	if dir == g.top || strings.HasPrefix(dir, g.top+string(filepath.Separator)) {
		return g.top, nil
	}
	return "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
}

// Tops gives the top as its own common git folder, so as its main
// worktree too.
func (g fakeGit) Tops(ctx context.Context, dir string) (top, common string, err error) {
	top, err = g.TopLevel(ctx, dir)
	return top, top, err
}

func (g fakeGit) CommonDir(_ context.Context, dir string) (string, error) {
	return filepath.Join(dir, ".git"), nil
}

func (g fakeGit) Remotes(context.Context, string) ([]git.Remote, error) {
	return []git.Remote{{Name: "origin", URL: "git@github.com:acme/infra.git"}}, nil
}

// path is s as a unit path, which a test gives as a constant.
func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, file, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(file))
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
