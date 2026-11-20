package lists_test

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// 3.1.7, 6.1.2, 2.3.9: output reads, in one call, the units a plan's checks
// found, with the plan profile and the tiers' output_args, each unit's read
// as Terragrunt gave it, one it left out among them.
func TestOutputsReadsWhatThePlansChecksFound(t *testing.T) {
	units := []terragrunt.Unit{{Path: prodDB}, {Path: prodAPI, Dependencies: []unit.Path{prodDB}}}
	s := &surveyor{read: start.Read{
		Input:  terragrunt.RunInput{Root: root, Units: units, Profile: "acme-prod", Parallelism: 4},
		Policy: config.Policy{Profiles: map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"}, OutputArgs: []string{"-no-color"}},
	}}
	endpoint := terragrunt.Output{Name: "endpoint", Value: jsontext.Value(`"db.acme.internal:5432"`)}
	f := &tg{outputs: []terragrunt.UnitOutputs{
		{Unit: prodDB, Status: terragrunt.StatusExcluded, Reason: terragrunt.ReasonExcludeBlock},
		{Unit: prodAPI, Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{endpoint}},
	}}

	got, err := lister(s, f, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "acme-prod"})

	if err != nil || fmt.Sprint(got) != fmt.Sprint(f.outputs) {
		t.Errorf("Outputs() = %+v, %v; want Terragrunt's reads", got, err)
	}
	if r := f.read; len(r) != 1 || fmt.Sprint(r[0].Units) != fmt.Sprint(units) || r[0].Profile != "acme-prod" || r[0].Parallelism != 4 ||
		!slices.Equal(r[0].Args, []string{"-no-color"}) || r[0].Dir == "" {
		t.Errorf("Outputs() read %+v, want the checked units under acme-prod, with -no-color, in a folder of its own", r)
	}
	if len(s.asked) != 1 || s.asked[0].Target != "acme-prod" {
		t.Errorf("Outputs() read %+v, want acme-prod", s.asked)
	}
}

// What a plan's checks refuse, output refuses, reading nothing: a
// *lists.RefusedError, with the accounts the checks found.
func TestOutputsRefusesWhatThePlansChecksRefuse(t *testing.T) {
	refusal := &config.ProfilesError{}
	accounts := map[unit.Path]account.Account{prodAPI: prod, stagingAPI: staging}
	f := &tg{}

	_, err := lister(&surveyor{read: start.Read{Accounts: accounts}, err: refusal}, f, nil, records(t, nil)).
		Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	r, ok := errors.AsType[*lists.RefusedError](err)
	if !ok || !errors.Is(err, refusal) || len(r.Accounts) != 2 || len(f.read) != 0 {
		t.Errorf("Outputs() = %v, reading %d; want the refusal, with its accounts, reading nothing", err, len(f.read))
	}
}

// A read Terragrunt fails is its error, no refusal: the checks passed.
func TestOutputsFailsWithTerragrunt(t *testing.T) {
	failed := &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Err: cloud.ErrExpired}
	s := &surveyor{read: start.Read{Input: terragrunt.RunInput{Root: root, Units: []terragrunt.Unit{{Path: prodAPI}}}}}

	_, err := lister(s, &tg{err: failed}, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	if _, refused := errors.AsType[*lists.RefusedError](err); !errors.Is(err, failed) || refused {
		t.Errorf("Outputs() = %v, want Terragrunt's error, no refusal", err)
	}
}
