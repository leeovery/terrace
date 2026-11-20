package cli_test

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// fakeLists gives the lists the test sets, or refuses with err, keeping
// what it was asked.
type fakeLists struct {
	outputs  lists.Outputs
	units    []lists.Unit
	accounts []lists.Account
	err      error
	asked    []start.SurveyInput
}

func (f *fakeLists) Outputs(_ context.Context, in start.SurveyInput) (lists.Outputs, error) {
	f.asked = append(f.asked, in)
	return f.outputs, f.err
}

func (f *fakeLists) Units(_ context.Context, in start.SurveyInput) ([]lists.Unit, error) {
	f.asked = append(f.asked, in)
	return f.units, f.err
}

func (f *fakeLists) Accounts(_ context.Context, cwd string) ([]lists.Account, error) {
	f.asked = append(f.asked, start.SurveyInput{Cwd: cwd})
	return f.accounts, f.err
}

// someOutputs are database's outputs, a password among them, service's
// none, and cdn left out.
func someOutputs() lists.Outputs {
	return lists.Outputs{
		Units: []lists.UnitOutputs{
			{Unit: database, Outputs: []terragrunt.Output{
				{Name: "endpoint", Value: jsontext.Value(`"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"`)},
				{Name: "password", Sensitive: true},
				{Name: "ports", Value: jsontext.Value("[\n  5432,\n  5433\n]")},
			}},
			{Unit: service, Outputs: []terragrunt.Output{}},
		},
		Excluded: []unit.Path{cdn},
	}
}

// 3.4.15: output --json gives each unit's outputs by name, a sensitive one
// with "sensitive": true and no value, and the units left out.
func TestOutputGivesEachUnitsOutputsByName(t *testing.T) {
	w := newWorld(t)
	w.lists.outputs = someOutputs()

	code, stdout, stderr := w.terrace("output", "acme-prod/production", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace output --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "output.json", stdout)
	if in := w.lists.asked; len(in) != 1 || in[0] != (start.SurveyInput{Cwd: root, Target: "acme-prod/production"}) {
		t.Errorf("terrace output asked %+v, want acme-prod/production from %s", in, root)
	}
}

// 13.2.4: without --json, until the lists' views come, output prints a
// line for each output, a sensitive one without its value.
func TestOutputPrintsALineForEachOutput(t *testing.T) {
	w := newWorld(t)
	w.lists.outputs = someOutputs()

	code, stdout, _ := w.terrace("output", ".")

	want := "acme-prod/production/api/database · endpoint = \"acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432\"\n" +
		"acme-prod/production/api/database · password (sensitive)\n" +
		"acme-prod/production/api/database · ports = [5432,5433]\n" +
		"acme-prod/production/api/service · no outputs\n" +
		"acme-prod/production/web/cdn · excluded\n"
	if code != 0 || stdout != want {
		t.Errorf("terrace output = %d,\n%s\nwant 0 and\n%s", code, stdout, want)
	}
}

// 3.1.22: output needs a target.
func TestOutputNeedsATarget(t *testing.T) {
	code, _, stderr := newWorld(t).terrace("output")

	if code != 2 || !strings.Contains(stderr, "accepts 1 arg(s), received 0") {
		t.Errorf("terrace output = %d, %q; want 2, a usage error", code, stderr)
	}
}

// 3.4.16, 3.5.4, 6.3.5: output refuses as a plan would before it starts,
// by the refusal's kind, with the login as its next step.
func TestOutputIsRefusedAsAPlanWouldBe(t *testing.T) {
	w := newWorld(t)
	w.lists.err = &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Login: "aws sso login --profile acme-prod", Err: cloud.ErrExpired}

	code, stdout, _ := w.terrace("output", "acme-prod/production", "--json")

	var doc struct {
		Error struct {
			Kind errkind.Kind `json:"kind"`
			Next []struct {
				Command string `json:"command"`
			} `json:"next"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("terrace output --json printed %q: %v", stdout, err)
	}
	if code != 3 || doc.Error.Kind != errkind.KindSignedOut || len(doc.Error.Next) != 1 || doc.Error.Next[0].Command != "aws sso login --profile acme-prod" {
		t.Errorf("terrace output --json = %d, %s; want 3, signed_out, with the login next", code, stdout)
	}
}

// someUnits are vpc, applied by n4p8 and drifted since, held by k7f2;
// database, never applied, held by k7f2 with no changes; and cdn, left out
// of plans.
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
		{Path: cdn, Tier: config.DefaultTier, Excluded: true},
	}
}

// 3.4.14, 3.1.17: ls --json gives each unit with its tier, last apply,
// drift, whether it's excluded and the runs that hold it; with no path, it
// lists the current folder.
func TestLsGivesEachUnitWithWhatTheRunsSay(t *testing.T) {
	w := newWorld(t)
	w.lists.units = someUnits()

	code, stdout, stderr := w.terrace("ls", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace ls --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "ls.json", stdout)
	if in := w.lists.asked; len(in) != 1 || in[0] != (start.SurveyInput{Cwd: root, Target: "."}) {
		t.Errorf("terrace ls asked %+v, want the current folder, %s", in, root)
	}
}

// 13.2.4: without --json, ls prints a line for each unit.
func TestLsPrintsALineForEachUnit(t *testing.T) {
	w := newWorld(t)
	w.lists.units = someUnits()

	code, stdout, _ := w.terrace("ls", "acme-prod")

	want := "acme-prod/production/platform/vpc · production · applied 2026-11-14T14:00:00+01:00 by n4p8, done · " +
		"▲ drift: aws_security_group.db, found by b6m3 · in k7f2, waiting\n" +
		"acme-prod/production/api/database · production · in k7f2, waiting\n" +
		"acme-prod/production/web/cdn · default · excluded\n"
	if code != 0 || stdout != want || w.lists.asked[0].Target != "acme-prod" {
		t.Errorf("terrace ls acme-prod = %d,\n%s\nasking %+v; want 0 and\n%s", code, stdout, w.lists.asked, want)
	}
}

// someAccounts are acme-prod, signed in through a sign-in that renews
// itself, whose everyday credentials can delete; and acme-shared, signed
// out, its delete sign-in not set up.
func someAccounts() []lists.Account {
	return []lists.Account{
		{
			Name: "acme-prod", ID: "111122223333", Profile: "acme-prod", Tiers: []config.TierName{"production"},
			Login:        lists.Login{SignedIn: true, Renews: true, Command: "aws sso login --profile acme-prod"},
			DeleteSignin: &lists.DeleteSignin{Profile: "acme-prod-delete", SetUp: true},
			Write:        lists.Write{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch},
		},
		{
			Name: "acme-shared", ID: "777788889999", Profile: "acme-shared", Tiers: []config.TierName{"shared"},
			Login:        lists.Login{ExpiredAt: epoch.Add(-time.Hour), Command: "aws sso login --profile acme-shared"},
			DeleteSignin: &lists.DeleteSignin{Profile: "acme-shared-delete"},
			Write:        lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}},
		},
	}
}

// 3.4.13, 3.4.21, 5.7: accounts --json gives each account with its login,
// its delete sign-in and can_delete; a signed-out account is a fact on its
// row, and the command did what it was asked.
func TestAccountsGivesEachAccount(t *testing.T) {
	w := newWorld(t)
	w.lists.accounts = someAccounts()

	code, stdout, stderr := w.terrace("accounts", "--json")

	if code != 0 || stderr != "" {
		t.Errorf("terrace accounts --json = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	golden(t, "accounts.json", stdout)
}

// 13.2.4: without --json, accounts prints a line for each account.
func TestAccountsPrintsALineForEachAccount(t *testing.T) {
	w := newWorld(t)
	w.lists.accounts = someAccounts()

	code, stdout, _ := w.terrace("accounts")

	want := "acme-prod 111122223333 · signed in · delete sign-in acme-prod-delete set up · " +
		"▲ your everyday credentials can delete here, so the agent could delete without your sign-in\n" +
		"acme-shared 777788889999 · signed out; to sign in: aws sso login --profile acme-shared · " +
		"delete sign-in acme-shared-delete not set up · can't check whether your everyday credentials can delete: signed_out\n"
	if code != 0 || stdout != want {
		t.Errorf("terrace accounts = %d,\n%s\nwant 0 and\n%s", code, stdout, want)
	}
}
