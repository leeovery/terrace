package lists_test

import (
	"encoding/json/jsontext"
	"errors"
	"reflect"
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

// 3.1.7, 6.1.2, 2.3.9, 2.6.4: output reads each unit the read's checks
// found, with the plan profile and the tiers' output_args, in run order,
// but those whose exclude blocks leave them out of output, which it names.
func TestOutputsReadsEachUnitButTheExcluded(t *testing.T) {
	s := &surveyor{
		survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod, prodDB: prod, sandboxApp: prod}, prodAPI, prodDB, sandboxApp),
		policy: config.Policy{Profiles: map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"}, OutputArgs: []string{"-no-color"}},
	}
	endpoint := terragrunt.Output{Name: "endpoint", Value: jsontext.Value(`"db.acme.internal:5432"`)}
	f := &tg{excluded: []unit.Path{prodDB}, outputs: map[unit.Path][]terragrunt.Output{prodAPI: {endpoint}, sandboxApp: {}}}

	got, err := lister(s, f, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "acme-prod"})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	want := lists.Outputs{
		Units:    []lists.UnitOutputs{{Unit: prodAPI, Outputs: []terragrunt.Output{endpoint}}, {Unit: sandboxApp, Outputs: []terragrunt.Output{}}},
		Excluded: []unit.Path{prodDB},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Outputs() = %+v, want %+v", got, want)
	}
	if ex := f.excludes; len(ex) != 1 || ex[0].Command != "output" || ex[0].Profile != "acme-prod" || ex[0].Root != root {
		t.Errorf("Outputs() asked for the excluded units with %+v, want output's, under acme-prod", ex)
	}
	if r := f.read; len(r) != 1 || !slices.Equal(r[0].Units, []unit.Path{prodAPI, sandboxApp}) || r[0].Profile != "acme-prod" || !slices.Equal(r[0].Args, []string{"-no-color"}) {
		t.Errorf("Outputs() read %+v, want api and the sandbox under acme-prod, with -no-color", r)
	}
	if len(s.asked) != 1 || s.asked[0].Target != "acme-prod" {
		t.Errorf("Outputs() surveyed %+v, want acme-prod", s.asked)
	}
}

// What a read's checks refuse, output refuses, reading nothing.
func TestOutputsRefusesWhatTheReadRefuses(t *testing.T) {
	refused := &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Err: cloud.ErrExpired}
	f := &tg{}

	_, err := lister(&surveyor{err: refused}, f, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	if !errors.Is(err, refused) || len(f.read) != 0 || len(f.excludes) != 0 {
		t.Errorf("Outputs() = %v, reading %d and finding %d; want the refusal, reading nothing", err, len(f.read), len(f.excludes))
	}
}
