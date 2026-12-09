package cli_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// fakeLists gives the lists the test sets, or refuses with err, keeping
// what it was asked, from whichever goroutine asks.
type fakeLists struct {
	mu       sync.Mutex
	outputs  []terragrunt.UnitOutputs
	units    []lists.Unit
	accounts []lists.Account
	target   unit.Path
	rootName string
	err      error
	asked    []survey
	// finding holds the estate back until it's closed, where it's set, deaf
	// to its ctx's end where deaf is; panics is what the estate panics
	// with; and logins counts the times the logins were asked.
	finding     chan struct{}
	deaf        bool
	loginsPanic any
	// found is whether an estate has returned.
	found  atomic.Bool
	panics any
	logins int
	// working is what outputs, units and accounts do as they gather, where
	// it's set: what they tell as they go, the time they take, and their
	// failure, if any.
	working func(ctx context.Context, tell progress.Tell) error
}

// work does what working does, where it's set.
func (f *fakeLists) work(ctx context.Context, tell progress.Tell) error {
	if f.working == nil {
		return nil
	}
	return f.working(ctx, tell)
}

// Outputs fails with ctx's error where ctx has ended, as a read stopped
// by it does.
func (f *fakeLists) Outputs(ctx context.Context, in start.SurveyInput) (lists.Listing[terragrunt.UnitOutputs], error) {
	f.ask(in)
	if err := f.work(ctx, in.Tell); err != nil {
		return lists.Listing[terragrunt.UnitOutputs]{}, err
	}
	if err := ctx.Err(); err != nil {
		return lists.Listing[terragrunt.UnitOutputs]{}, err
	}
	return lists.Listing[terragrunt.UnitOutputs]{Target: f.targetOf(in), RootName: f.root(), Units: f.outputs}, f.err
}

func (f *fakeLists) Units(ctx context.Context, in start.SurveyInput) (lists.Listing[lists.Unit], error) {
	f.ask(in)
	if err := f.work(ctx, in.Tell); err != nil {
		return lists.Listing[lists.Unit]{}, err
	}
	return lists.Listing[lists.Unit]{Target: f.targetOf(in), RootName: f.root(), Units: f.units}, f.err
}

// survey is what a list was asked to survey: a start.SurveyInput's
// folder, target and whole, its Tell aside.
type survey struct {
	Cwd, Target string
	Whole       bool
}

// ask keeps in as asked.
func (f *fakeLists) ask(in start.SurveyInput) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, survey{Cwd: in.Cwd, Target: in.Target, Whole: in.Whole})
}

// root is the repo's name, as its identity gives it: infra, where the test
// sets none.
func (f *fakeLists) root() string {
	if f.rootName == "" {
		return "infra"
	}
	return f.rootName
}

// targetOf is in's target as a survey finds it, read from the root, as
// the tests run there, where the test sets none.
func (f *fakeLists) targetOf(in start.SurveyInput) unit.Path {
	if !f.target.IsZero() {
		return f.target
	}
	p, err := unit.ParsePath(in.Target)
	if err != nil {
		return unit.Root()
	}
	return p
}

func (f *fakeLists) Accounts(ctx context.Context, cwd string, tell progress.Tell) ([]lists.Account, error) {
	f.ask(start.SurveyInput{Cwd: cwd})
	if err := f.work(ctx, tell); err != nil {
		return nil, err
	}
	return f.accounts, f.err
}

// Estate is the whole repo's units, as Units lists them: once finding is
// closed, where it's set, and failing with ctx's error where ctx ends
// first and the estate hears it; panicking with panics, where it's set.
func (f *fakeLists) Estate(ctx context.Context, cwd string) (lists.Estate, error) {
	f.ask(start.SurveyInput{Cwd: cwd, Whole: true})
	defer f.found.Store(true)
	if f.finding != nil {
		select {
		case <-f.finding:
		case <-f.heard(ctx):
			return lists.Estate{}, ctx.Err()
		}
	}
	if f.panics != nil {
		panic(f.panics)
	}
	return lists.Estate{RootName: f.root(), Units: f.units}, f.err
}

// heard is ctx's end, where the estate hears it: never, where it's deaf,
// as a discovery stopped holds on through the runner's grace.
func (f *fakeLists) heard(ctx context.Context) <-chan struct{} {
	if f.deaf {
		return nil
	}
	return ctx.Done()
}

// Logins are the accounts, asked again each time; panicking with
// loginsPanic, where it's set.
func (f *fakeLists) Logins(context.Context, lists.Estate, progress.Tell) ([]lists.Account, error) {
	if f.loginsPanic != nil {
		panic(f.loginsPanic)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.logins++
	return f.accounts, f.err
}

var (
	broken = path("acme-prod/production/api/broken")
	logs   = path("acme-prod/production/ops/logs")
	quiet  = path("acme-prod/production/ops/quiet")
)

// someReads are database's outputs, a password among them; service's none;
// cdn left out by its exclude block; broken's read failed; alarms', which
// printed JSON terrace can't read; logs', which Terragrunt's log cut a
// character in; and quiet's, which printed nothing.
func someReads() []terragrunt.UnitOutputs {
	return []terragrunt.UnitOutputs{
		{Unit: database, Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{
			{Name: "endpoint", Value: jsontext.Value(`"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"`)},
			{Name: "password", Sensitive: true},
			{Name: "ports", Value: jsontext.Value("[\n  5432,\n  5433\n]")},
		}},
		{Unit: service, Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{}},
		{Unit: cdn, Status: terragrunt.StatusExcluded, Reason: terragrunt.ReasonExcludeBlock},
		{Unit: broken, Status: terragrunt.StatusFailed, Reason: terragrunt.ReasonRunError,
			Cause: "downloading source url file:///no/such/module\n", Diagnostic: []string{"Error: Module not found"}},
		{Unit: alarms, Status: terragrunt.StatusSucceeded, Err: terragrunt.ErrUnreadableOutputs},
		{Unit: logs, Status: terragrunt.StatusSucceeded, Err: terragrunt.ErrCutOutputs},
		{Unit: quiet, Status: terragrunt.StatusSucceeded, Err: terragrunt.ErrNoOutputsPrinted},
	}
}

// 3.4.15: output --json gives each unit's read: its outputs by name, a
// sensitive one with "sensitive": true and no value; and where it didn't
// succeed, Terragrunt's result, reason and words.
func TestOutputGivesEachUnitsRead(t *testing.T) {
	w := newWorld(t)
	w.lists.outputs = someReads()

	code, stdout, stderr := w.terrace("output", "acme-prod/production", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace output --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "output.json", stdout)
	if in := w.lists.asked; len(in) != 1 || in[0] != (survey{Cwd: root, Target: "acme-prod/production"}) {
		t.Errorf("terrace output asked %+v, want acme-prod/production from %s", in, root)
	}
}

// 8.2.3: without --json, output prints its list, outside a terminal as
// plain text at the flow's widest: each unit named from the target, a
// sensitive output without its value, and why a unit with none has none.
func TestOutputPrintsItsList(t *testing.T) {
	w := newWorld(t)
	w.lists.outputs = someReads()

	code, stdout, _ := w.terrace("output", "acme-prod/production")

	if code != 0 {
		t.Errorf("terrace output = %d, want 0", code)
	}
	golden(t, "output.txt", stdout)
}

// output names its units from the target the read found, not as it was
// given, and the root, a unit, by the repo's name as its identity gives it.
func TestOutputNamesItsUnitsFromTheTargetTheReadFound(t *testing.T) {
	tests := []struct {
		name   string
		target unit.Path
		reads  []terragrunt.UnitOutputs
		want   string
	}{
		{"from the target found, the folder they share named once", path("acme-prod/production"),
			[]terragrunt.UnitOutputs{{Unit: database, Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{}}},
			" api\n\n database\n"},
		{"the root, by the repo's name", unit.Root(),
			[]terragrunt.UnitOutputs{{Unit: unit.Root(), Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{}}},
			"\n estate\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.outputs, w.lists.target, w.lists.rootName = tt.reads, tt.target, "estate"

			code, stdout, _ := w.terrace("output", "./here")

			if code != 0 || !strings.Contains(stdout, tt.want) {
				t.Errorf("terrace output = %d,\n%s\nwant %q in it", code, stdout, tt.want)
			}
		})
	}
}

// 3.1.22: output needs a target.
func TestOutputNeedsATarget(t *testing.T) {
	code, _, stderr := newWorld(t).terrace("output")

	if want := "terrace: output needs a target, the folder of units whose outputs to read: terrace output <target>\n"; code != 2 || stderr != want {
		t.Errorf("terrace output = %d, %q; want 2, a usage error", code, stderr)
	}
}

// An empty target names no folder: a usage error, which says so.
func TestAnEmptyTargetIsAUsageError(t *testing.T) {
	w := newWorld(t)
	w.lists.err = &lists.RefusedError{Err: start.ErrNoTarget}

	code, _, stderr := w.terrace("output", "")

	if code != 2 || !strings.Contains(stderr, "an empty target names no folder") {
		t.Errorf(`terrace output "" = %d, %q; want 2, saying an empty target names no folder`, code, stderr)
	}
}

// A list stops as the process is sent SIGTERM or SIGHUP, exiting as an
// interrupt; a start's view takes them as a detach, exiting 0 with its run
// going on (4.8.7).
func TestAListStopsOnSIGTERMAndSIGHUP(t *testing.T) {
	w := newWorld(t)
	var terminated []string
	w.terminated = func(ctx context.Context) (context.Context, context.CancelFunc) {
		terminated = append(terminated, "asked")
		ended, cancel := context.WithCancel(ctx)
		cancel()
		return ended, cancel
	}

	code, _, _ := w.terrace("output", ".")
	planCode, planOut, planErr := w.terrace("plan", "acme-prod/production")

	if code != 130 {
		t.Errorf("terrace output . as SIGTERM comes = %d, want 130, as an interrupt", code)
	}
	if planCode != 0 || planErr != "" || !strings.Contains(planOut, "you stopped watching at 14:00 · k7f2 is still running") {
		t.Errorf("terrace plan as SIGTERM comes = %d, %q, stderr %q; want 0, its view detached from the run", planCode, planOut, planErr)
	}
	if len(terminated) != 2 {
		t.Errorf("SIGTERM taken by %d commands, want the list and the view", len(terminated))
	}
}

// refusalDoc is an error document, as far as the tests read it.
type refusalDoc struct {
	Error struct {
		Kind    errkind.Kind `json:"kind"`
		Message string       `json:"message"`
		Next    []struct {
			Command string `json:"command"`
		} `json:"next"`
	} `json:"error"`
}

func refusalOf(t *testing.T, stdout string) refusalDoc {
	t.Helper()
	var doc refusalDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("--json printed %q: %v", stdout, err)
	}
	return doc
}

// 3.4.16, 3.5.4, 6.3.5: output refuses as a plan would before it reads, by
// the refusal's kind, exiting 3, with the login as its next step.
func TestOutputIsRefusedAsAPlanWouldBe(t *testing.T) {
	w := newWorld(t)
	w.lists.err = &lists.RefusedError{Err: &cloud.SignedOutError{
		Credentials: cloud.ProfileCredentials("acme-prod"), Login: "aws sso login --profile acme-prod", Err: cloud.ErrExpired,
	}}

	code, stdout, _ := w.terrace("output", "acme-prod/production", "--json")

	doc := refusalOf(t, stdout)
	if code != 3 || doc.Error.Kind != errkind.KindSignedOut || len(doc.Error.Next) != 1 || doc.Error.Next[0].Command != "aws sso login --profile acme-prod" {
		t.Errorf("terrace output --json = %d, %s; want 3, signed_out, with the login next", code, stdout)
	}
}

// 2.4.5: output reads its units in one Terragrunt call, so units that need
// different plan profiles refuse it, as a read: its next steps read each
// account's folder on its own, or, where an account's own units need more
// than one profile, the shared folder of each need's units.
func TestOutputOfProfilesThatDifferReadsEachAccountApart(t *testing.T) {
	prodAPI, prodWeb := path("acme-prod/production/api/service"), path("acme-prod/production/web/cdn")
	stagingAPI := path("acme-staging/staging/api/service")
	accounts := map[unit.Path]account.Account{
		prodAPI:    {Name: "acme-prod", Dir: path("acme-prod"), ID: "111122223333"},
		prodWeb:    {Name: "acme-prod", Dir: path("acme-prod"), ID: "111122223333"},
		stagingAPI: {Name: "acme-staging", Dir: path("acme-staging"), ID: "444455556666"},
	}
	tests := []struct {
		name  string
		needs []config.ProfileNeed
		want  []string
	}{
		{"one profile an account", []config.ProfileNeed{
			{Account: "acme-prod", Profile: "acme-prod", Units: []unit.Path{prodAPI, prodWeb}},
			{Account: "acme-staging", Profile: "acme-staging", Units: []unit.Path{stagingAPI}},
		}, []string{"terrace output acme-prod", "terrace output acme-staging"}},
		{"an account whose units need two", []config.ProfileNeed{
			{Account: "acme-prod", Profile: "acme-prod", Units: []unit.Path{prodAPI}},
			{Account: "acme-prod", Profile: "acme-prod-web", Units: []unit.Path{prodWeb}},
			{Account: "acme-staging", Profile: "acme-staging", Units: []unit.Path{stagingAPI}},
		}, []string{"terrace output acme-prod/production/api/service", "terrace output acme-prod/production/web/cdn", "terrace output acme-staging"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.err = &lists.RefusedError{
				Err:      &config.ProfilesError{Conflicts: []config.ProfileConflict{{Phase: config.PhasePlan, Needs: tt.needs}}},
				Accounts: accounts,
			}

			code, stdout, _ := w.terrace("output", ".", "--json")

			doc := refusalOf(t, stdout)
			next := make([]string, len(doc.Error.Next))
			for i, n := range doc.Error.Next {
				next[i] = n.Command
			}
			if code != 3 || doc.Error.Kind != errkind.KindProfiles || !strings.HasPrefix(doc.Error.Message, "terrace output reads all its units under one profile") ||
				!slices.Equal(next, tt.want) {
				t.Errorf("terrace output . --json = %d, %s; want 3, profiles, worded as a read, with %q next", code, stdout, tt.want)
			}
		})
	}
}

// 3.5.4, 3.5.8: a list refused before it reads anything, as for a tool
// below its minimum, exits 3, as a start's refusal does; a record a later
// terrace wrote, met as ls reads the kept runs, exits 1.
func TestListsExitAsTheirErrorsAre(t *testing.T) {
	later := &record.UnreadableError{Code: "k7f2", Dir: "/state/runs/k7f2", Err: record.ErrNoStart}
	tests := []struct {
		name string
		args []string
		err  error
		code int
	}{
		{"output of a Terragrunt below its minimum", []string{"output", "."},
			&lists.RefusedError{Err: &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "0.50.0", Minimum: terragrunt.ToolTerragrunt.Minimum()}}, 3},
		{"ls of config terrace can't read", []string{"ls"}, &lists.RefusedError{Err: &config.ProfilesError{}}, 3},
		{"ls meeting a later terrace's record", []string{"ls"}, later, 1},
		{"output Terragrunt fails, of config it can't parse", []string{"output", "."},
			&lists.ReadError{Err: &terragrunt.Error{Said: "Unclosed configuration block", Err: errors.New("exit status 1")}}, 1},
		{"output with a state folder it can't use", []string{"output", "."}, &record.StateFolderError{Dir: "/state", FileSystem: "smbfs"}, 3},
		{"output of an empty target", []string{"output", ""}, &lists.RefusedError{Err: start.ErrNoTarget}, 2},
		{"ls of an empty target", []string{"ls", ""}, &lists.RefusedError{Err: start.ErrNoTarget}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.err = tt.err

			if code, _, stderr := w.terrace(tt.args...); code != tt.code {
				t.Errorf("terrace %q = %d, %q; want %d", tt.args, code, stderr, tt.code)
			}
		})
	}
}

// someUnits are vpc, applied by n4p8 and drifted since, held by k7f2;
// database, never applied, held by k7f2 with no changes; and cdn, left out
// of plan b6m3 by its exclude block, held by x9q2, whose record can't be
// read to its start.
func someUnits() []lists.Unit {
	totals := seam.Totals{Change: 1}
	return []lists.Unit{
		{
			Path: vpc, Tier: "production",
			LastApply: &runs.Apply{At: epoch.Add(-72 * time.Hour), Run: "n4p8", Verb: config.VerbApply, State: seam.StateDone},
			Drift:     &runs.Drift{Resources: []string{"aws_security_group.db"}, Run: "b6m3", At: epoch.Add(-time.Hour)},
			Holding:   []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting, Totals: &totals}},
		},
		{Path: database, Tier: "production", Holding: []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting}}},
		{Path: cdn, Tier: config.DefaultTier, Excluded: &runs.Excluded{Reason: "exclude block", Run: "b6m3"},
			Holding: []runs.Holding{{Run: "x9q2", Unreadable: &record.UnreadableError{Code: "x9q2", Dir: "/state/runs/x9q2", Err: record.ErrNoStart}}}},
	}
}

// 3.4.14, 3.1.17: ls --json gives each unit with its tier, last apply,
// drift, Terragrunt's leaving it out and the runs that hold it; with no
// path, it lists the current folder.
func TestLsGivesEachUnitWithWhatTheRunsSay(t *testing.T) {
	w := newWorld(t)
	w.lists.units = someUnits()

	code, stdout, stderr := w.terrace("ls", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace ls --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "ls.json", stdout)
	if in := w.lists.asked; len(in) != 1 || in[0] != (survey{Cwd: root, Target: "."}) {
		t.Errorf("terrace ls asked %+v, want the current folder, %s", in, root)
	}
}

// 8.2.3: without --json, ls prints the folder tree under its path,
// outside a terminal as plain text at the flow's widest.
func TestLsPrintsItsTree(t *testing.T) {
	w := newWorld(t)
	w.lists.units = someUnits()

	code, stdout, _ := w.terrace("ls", "acme-prod")

	if code != 0 || w.lists.asked[0].Target != "acme-prod" {
		t.Errorf("terrace ls acme-prod = %d, asking %+v; want 0 and acme-prod", code, w.lists.asked)
	}
	golden(t, "ls.txt", stdout)
}

// ls of a unit lists the unit, as the survey found the target, its folder's
// name on the top row; of the root, a unit beside others, the root by the
// repo's name, with the units under it below it.
func TestLsOfAUnitListsTheUnit(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		target unit.Path
		units  []lists.Unit
		want   []string
	}{
		{"a unit", []string{"ls", "acme-prod/production/api"}, path("acme-prod/production/api"),
			[]lists.Unit{{Path: path("acme-prod/production/api"), Tier: "production"}},
			[]string{"\n   api ", "production    —"}},
		{"the root, a unit beside others", []string{"ls"}, unit.Root(),
			[]lists.Unit{{Path: unit.Root(), Tier: config.DefaultTier}, {Path: path("acme-prod/vpc"), Tier: "production"}},
			[]string{"\n   infra ", "\n   └─ acme-prod ", "\n      └─ vpc "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.units, w.lists.target = tt.units, tt.target

			code, stdout, _ := w.terrace(tt.args...)

			for _, want := range tt.want {
				if code != 0 || !strings.Contains(stdout, want) {
					t.Errorf("terrace %s = %d,\n%s\nwant 0 and %q in it", strings.Join(tt.args, " "), code, stdout, want)
				}
			}
		})
	}
}

// someAccounts are acme-prod, its plan profile signed in through a sign-in
// that renews itself, which can delete, and its apply profile signed out;
// acme-shared, whose environment credentials reach another account, its
// delete sign-in not set up; and acme-staging, whose staging tier names no
// delete sign-in.
func someAccounts() []lists.Account {
	return []lists.Account{
		{
			Name: "acme-prod", ID: "111122223333", Tiers: []config.TierName{"production"}, Gated: []config.TierName{"production"}, Units: 40,
			Profiles: []lists.Profile{
				{Profile: "acme-prod", Phases: []config.Phase{config.PhasePlan},
					Login: lists.Login{SignedIn: true, Renews: true, Command: "aws sso login --profile acme-prod"},
					Write: lists.Write{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch}},
				{Profile: "acme-prod-apply", Phases: []config.Phase{config.PhaseApply},
					Login: lists.Login{ExpiredAt: epoch.Add(-time.Hour), Command: "aws sso login --profile acme-prod-apply"},
					Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}},
			},
			DeleteSignins: []lists.DeleteSignin{{Profile: "acme-prod-delete"}},
		},
		{
			Name: "acme-shared", ID: "777788889999", Tiers: []config.TierName{"shared"},
			Profiles: []lists.Profile{
				{Phases: []config.Phase{config.PhasePlan, config.PhaseApply}, Login: lists.Login{SignedIn: true, Reaches: "444455556666"},
					Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedAccountMismatch, Detail: "444455556666"}}},
			},
			DeleteSignins: []lists.DeleteSignin{{Profile: "acme-shared-delete", NotSetUp: lists.SigninMissing}},
		},
		{
			Name: "acme-staging", ID: "444455556666", Tiers: []config.TierName{"staging"}, Unsigned: []lists.UnsignedTier{{Tier: "staging", Unapprovable: lists.UnapprovableDestroys}},
			Profiles: []lists.Profile{
				{Profile: "acme-staging", Phases: []config.Phase{config.PhasePlan, config.PhaseApply},
					Login: lists.Login{Unchecked: outOfReach}, Write: lists.Write{Unchecked: outOfReach}},
			},
		},
	}
}

// unguardedAccounts are an estate's with no account guard, the
// environment holding no credentials, so its own config chooses them: no
// account terrace knows.
func unguardedAccounts() []lists.Account {
	empty := lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}
	return []lists.Account{{
		Tiers: []config.TierName{"production"},
		Profiles: []lists.Profile{{Phases: []config.Phase{config.PhasePlan, config.PhaseApply},
			Login: lists.Login{Unchecked: empty}, Write: lists.Write{Unchecked: empty}}},
	}}
}

// outOfReach is a login, and a write-access check, the cloud out of reach
// couldn't tell.
var outOfReach = lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "profile acme-staging: the cloud is out of reach"}

// 3.4.13, 3.4.21, 5.7: accounts --json gives each account with every
// everyday profile's login and write-access check, its delete sign-ins and
// can_delete; a signed-out profile, and one whose login couldn't be told,
// is a fact on its row, and the command did what it was asked.
func TestAccountsGivesEachAccount(t *testing.T) {
	w := newWorld(t)
	w.lists.accounts = someAccounts()

	code, stdout, stderr := w.terrace("accounts", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace accounts --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "accounts.json", stdout)
}

// 6.3.6, 3.4.35: with no account guard, the environment holding no
// credentials is a login that couldn't be told, signed_in null with its
// reason; and decision 83: the list says terrace doesn't know the estate's
// accounts, in place of a row for them.
func TestAccountsSaysTheEnvironmentHoldsNoCredentials(t *testing.T) {
	w := newWorld(t)
	w.lists.accounts = unguardedAccounts()

	code, stdout, stderr := w.terrace("accounts", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace accounts --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "accounts-environment-empty.json", stdout)

	code, stdout, _ = w.terrace("accounts")

	if want := "terrace doesn't know which AWS accounts this repo uses"; code != 0 || !strings.Contains(stdout, want) || strings.Contains(stdout, "the AWS login in your environment") {
		t.Errorf("terrace accounts = %d,\n%s\nwant 0 and %q, with no row for the AWS login in your environment", code, stdout, want)
	}
}

// 8.2.3: without --json, accounts prints its list, outside a terminal as
// plain text at the flow's widest.
func TestAccountsPrintsItsList(t *testing.T) {
	w := newWorld(t)
	w.lists.accounts = someAccounts()

	code, stdout, _ := w.terrace("accounts")

	if code != 0 {
		t.Errorf("terrace accounts = %d, want 0", code)
	}
	golden(t, "accounts.txt", stdout)
}
