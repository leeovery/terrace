package start_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// estate is the tests' terrace.hcl: an estate of three accounts, with a
// tier that never applies, one that applies freely, one that needs a
// person and a profile per account, and one that sets only destroy.
// signedEstate is estate with its shared tier naming a delete sign-in.
var signedEstate = strings.Replace(estate, "tier \"shared\" {\n", "tier \"shared\" {\n  delete_signin = \"{account}-delete\"\n", 1)

const estate = `
default {
  apply   = "allow"
  destroy = "human"
}

tier "legacy" {
  match     = ["legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

tier "sandbox" {
  match         = ["*/sandbox/**"]
  apply         = "allow"
  destroy       = "allow"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "shared" {
  match         = ["acme-shared/**"]
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}

data_holding = ["terraform_data"]
parallelism  = 10
source_map   = { "git::https://github.com/acme/modules.git" = "../modules" }
`

// The estate's accounts, by their folders, and the IDs their guard files
// expect.
var accountIDs = map[string]account.ID{
	"acme-prod":    "111122223333",
	"acme-staging": "444455556666",
	"acme-shared":  "777788889999",
}

// The estate's units.
var (
	prodAPI      = path("acme-prod/production/eu-west-1/api")
	prodDatabase = path("acme-prod/production/eu-west-1/database")
	sandboxApp   = path("acme-prod/sandbox/eu-west-1/app")
	stagingAPI   = path("acme-staging/production/eu-west-1/api")
	sharedDNS    = path("acme-shared/shared/eu-west-1/dns")
	legacyDNS    = path("legacy/common/global/dns-writer-a")
	toolsCI      = path("tools/ci")
	// opsApp and stagingApp take the default tier, which names no profile.
	opsApp     = path("acme-prod/ops/eu-west-1/app")
	stagingApp = path("acme-staging/staging/eu-west-1/app")
)

func estateUnits() []unit.Path {
	return []unit.Path{prodAPI, prodDatabase, sandboxApp, stagingAPI, sharedDNS, legacyDNS, toolsCI, opsApp, stagingApp}
}

// here is the machine the tests' runs start on.
var here = seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}

var epoch = time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)

// origin is the remote every checkout of the estate shares.
const origin = "git@github.com:acme/infra.git"

// world is the estate on disk, in a git work tree of a fake git, with a
// scripted Terragrunt and cloud, and a state folder of its own.
type world struct {
	base    string
	root    string
	state   string
	git     *fakeGit
	tg      *terragrunttest.Fake
	cloud   *cloudtest.Fake
	environ []string
	now     time.Time
	codes   []seam.Code
}

// newWorld is the estate with config as its terrace.hcl, none where it's
// empty, every account signed in, and its root's units found.
func newWorld(t *testing.T, config string) *world {
	t.Helper()
	base, err := repo.Physical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{
		base:    base,
		state:   filepath.Join(base, "state"),
		git:     &fakeGit{},
		tg:      terragrunttest.New(),
		cloud:   cloudtest.New(),
		environ: []string{"PATH=/usr/bin:/bin"},
		now:     epoch,
		codes:   []seam.Code{"k7f2", "m5k3", "h3w8"},
	}
	w.root = w.checkout(t, "infra", config)
	w.signIn()
	w.discover(estateUnits()...)
	return w
}

// checkout lays the estate out in a checkout called name, with config as
// its terrace.hcl, and gives its root.
func (w *world) checkout(t *testing.T, name, config string) string {
	t.Helper()
	root := filepath.Join(w.base, name)
	for _, u := range estateUnits() {
		mkdir(t, filepath.Join(root, filepath.FromSlash(u.String())))
	}
	for folder, id := range accountIDs {
		write(t, filepath.Join(root, folder, "account.hcl"), fmt.Sprintf("locals {\n  account_id = %q\n}\n", id))
	}
	if config != "" {
		write(t, filepath.Join(root, repo.ConfigFile), config)
	}
	w.git.tops = append(w.git.tops, root)
	return root
}

// signIn signs every profile the estate names in to its account, and the
// environment's own credentials in to acme-prod.
func (w *world) signIn() {
	for folder, id := range accountIDs {
		for _, p := range []string{folder, folder + "-apply", folder + "-delete"} {
			w.cloud.SetIdentity(cloud.Identity{Credentials: profile(p), Account: id})
		}
	}
	w.cloud.SetIdentity(cloud.Identity{Credentials: cloud.EnvironmentCredentials(), Account: accountIDs["acme-prod"]})
}

// discover has every find find units, in the order given.
func (w *world) discover(units ...unit.Path) {
	w.tg.SetDiscovery(terragrunt.Discovery{Units: tgUnits(units...)}, nil)
}

func (w *world) starter() start.Starter {
	return start.Starter{
		Finder:     repo.Finder{Git: w.git, Stop: w.base},
		Terragrunt: w.tg,
		Cloud:      w.cloud,
		Environ:    w.environ,
		Records:    record.Config{Dir: w.state, Now: func() time.Time { return w.now }, Host: here, NewCode: w.newCode},
	}
}

// newCode draws the world's codes in order, then fails.
func (w *world) newCode() (seam.Code, error) {
	if len(w.codes) == 0 {
		return "", errors.New("no codes left to draw")
	}
	code := w.codes[0]
	w.codes = w.codes[1:]
	return code, nil
}

// start starts a run of verb over target, read from the root, as the
// agent.
func (w *world) start(t *testing.T, verb config.Verb, target string) (start.Started, error) {
	t.Helper()
	return w.startIn(t, w.root, verb, target)
}

func (w *world) startIn(t *testing.T, cwd string, verb config.Verb, target string) (start.Started, error) {
	t.Helper()
	started, err := w.starter().Start(t.Context(), start.Input{Verb: verb, Target: target, Cwd: cwd, By: seam.ByAgent})
	if err == nil {
		t.Cleanup(func() { _ = started.Lease.Close() })
	}
	return started, err
}

// started starts a run as start does, failing the test where it's refused.
func (w *world) started(t *testing.T, verb config.Verb, target string) start.Started {
	t.Helper()
	started, err := w.start(t, verb, target)
	if err != nil {
		t.Fatalf("Start(%s %s) error = %v", verb, target, err)
	}
	return started
}

// runs are the runs the world's records keep.
func (w *world) runs(t *testing.T) []record.RunState {
	t.Helper()
	s, err := record.Open(record.Config{
		Dir: w.state, Identity: repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Now: func() time.Time { return w.now }, Host: here, LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	runs, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

// logins counts the logins asked of the cloud, with every credentials the
// estate names.
func (w *world) logins() int {
	n := w.cloud.IdentityCalls(cloud.EnvironmentCredentials())
	for folder := range accountIDs {
		for _, p := range []string{folder, folder + "-apply", folder + "-delete"} {
			n += w.cloud.IdentityCalls(profile(p))
		}
	}
	return n
}

// fakeGit places folders in the work trees whose tops it holds, each
// with the estate's remote.
type fakeGit struct {
	tops []string
}

func (g *fakeGit) TopLevel(_ context.Context, dir string) (string, error) {
	for _, top := range g.tops {
		if dir == top || strings.HasPrefix(dir, top+string(filepath.Separator)) {
			return top, nil
		}
	}
	return "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
}

// Tops gives the top as its own common git folder, so as its main
// worktree too.
func (g *fakeGit) Tops(ctx context.Context, dir string) (top, common string, err error) {
	top, err = g.TopLevel(ctx, dir)
	return top, top, err
}

func (g *fakeGit) CommonDir(_ context.Context, dir string) (string, error) {
	return filepath.Join(dir, ".git"), nil
}

func (g *fakeGit) Remotes(context.Context, string) ([]git.Remote, error) {
	return []git.Remote{{Name: "origin", URL: origin}}, nil
}

func tgUnits(paths ...unit.Path) []terragrunt.Unit {
	units := make([]terragrunt.Unit, len(paths))
	for i, p := range paths {
		units[i] = terragrunt.Unit{Path: p}
	}
	return units
}

func profile(name string) cloud.Credentials {
	return cloud.ProfileCredentials(config.ProfileName(name))
}

// waiting puts run in round 1's question, which waits for the click.
func waiting(t *testing.T, run *record.Run) {
	t.Helper()
	for _, ev := range []seam.Event{
		seam.Summary{
			Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick,
			Units: []seam.UnitChanges{{Unit: prodAPI, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"}}}},
		},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: epoch.Add(time.Hour)},
	} {
		if _, _, err := run.Append(t.Context(), ev); err != nil {
			t.Fatalf("Append(%s) error = %v", ev.Type(), err)
		}
	}
}

// applying puts run in round 1's apply, approved.
func applying(t *testing.T, run *record.Run) {
	t.Helper()
	waiting(t, run)
	if _, err := run.Approve(t.Context(), seam.Question{Round: 1, Seq: 1}, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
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
