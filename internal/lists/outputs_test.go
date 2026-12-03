package lists_test

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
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
		Input:    terragrunt.RunInput{Root: root, Units: units, Profile: "acme-prod", Parallelism: 4},
		Policy:   config.Policy{Profiles: map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"}, OutputArgs: []string{"-no-color"}},
		Identity: identity, Target: path("acme-prod"),
	}}
	endpoint := terragrunt.Output{Name: "endpoint", Value: jsontext.Value(`"db.acme.internal:5432"`)}
	f := &tg{outputs: []terragrunt.UnitOutputs{
		{Unit: prodDB, Status: terragrunt.StatusExcluded, Reason: terragrunt.ReasonExcludeBlock},
		{Unit: prodAPI, Status: terragrunt.StatusSucceeded, Outputs: []terragrunt.Output{endpoint}},
	}}

	got, err := lister(s, f, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "acme-prod"})

	if err != nil || fmt.Sprint(got.Units) != fmt.Sprint(f.outputs) {
		t.Errorf("Outputs() = %+v, %v; want Terragrunt's reads", got, err)
	}
	if got.Target != path("acme-prod") || got.RootName != "infra" {
		t.Errorf("Outputs() of %s in %q, want acme-prod, as the read found it, in infra, the identity's name", got.Target, got.RootName)
	}
	if r := f.read; len(r) != 1 || fmt.Sprint(r[0].Units) != fmt.Sprint(units) || r[0].Profile != "acme-prod" || r[0].Parallelism != 4 ||
		!slices.Equal(r[0].Args, []string{"-no-color"}) || r[0].Dir == "" {
		t.Errorf("Outputs() read %+v, want the checked units under acme-prod, with -no-color, in a folder of its own", r)
	}
	if len(s.asked) != 1 || s.asked[0].Target != "acme-prod" {
		t.Errorf("Outputs() read %+v, want acme-prod", s.asked)
	}
}

// Decision 85: output tells its read of the units' outputs as it starts,
// counting the units, and as it lands; its checks have their tell too.
func TestOutputsTellsItsRead(t *testing.T) {
	units := []terragrunt.Unit{{Path: prodDB}, {Path: prodAPI}}
	s := &surveyor{read: start.Read{Input: terragrunt.RunInput{Root: root, Units: units}, Identity: identity}}
	var told []progress.Report
	tell := func(r progress.Report) { told = append(told, r) }

	if _, err := lister(s, &tg{}, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: ".", Tell: tell}); err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}

	want := []progress.Report{{Part: lists.PartOutputs, Count: 2}, {Part: lists.PartOutputs, Count: 2, Landed: true}}
	if !slices.Equal(told, want) {
		t.Errorf("Outputs() told %+v, want %+v", told, want)
	}
	if len(s.asked) != 1 || s.asked[0].Tell == nil {
		t.Errorf("Outputs() checked %+v, want its tell given to its checks", s.asked)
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

// A read Terragrunt fails is its error, a *lists.ReadError, no refusal:
// the checks passed.
func TestOutputsFailsWithTerragrunt(t *testing.T) {
	failed := &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Err: cloud.ErrExpired}
	s := &surveyor{read: start.Read{Input: terragrunt.RunInput{Root: root, Units: []terragrunt.Unit{{Path: prodAPI}}}}}

	_, err := lister(s, &tg{err: failed}, nil, records(t, nil)).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	_, read := errors.AsType[*lists.ReadError](err)
	if _, refused := errors.AsType[*lists.RefusedError](err); !errors.Is(err, failed) || !read || refused {
		t.Errorf("Outputs() = %v, want Terragrunt's error as a *lists.ReadError, no refusal", err)
	}
}

// The read streams through a log in a folder of its own in the state
// folder, the user's alone: the log's name goes as soon as Terragrunt
// starts, holding it open, and the folder once the read ends, whether it
// failed or not. Terragrunt's output holds the outputs in clear.
func TestOutputsStreamThroughAFolderTheyRemove(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"of a read that succeeds", nil},
		{"of a read that fails", errors.New("terragrunt failed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &surveyor{read: start.Read{Input: terragrunt.RunInput{Root: root, Units: []terragrunt.Unit{{Path: prodAPI}}}}}
			rec := records(t, nil)
			f := &tg{err: tt.err, during: func(in terragrunt.OutputsInput) {
				info, err := os.Stat(in.Dir)
				if err != nil || info.Mode() != fs.ModeDir|0o700 || filepath.Dir(filepath.Dir(in.Dir)) != rec.Dir {
					t.Errorf("the read's folder = %s, %v; want one of its own in %s, the user's alone", in.Dir, err, rec.Dir)
				}
				if in.LogFile == nil || filepath.Dir(in.LogFile.Name()) != in.Dir {
					t.Fatalf("the read's log = %v, want a file in its folder", in.LogFile)
				}
				if _, err := os.Stat(in.LogFile.Name()); err != nil {
					t.Errorf("the read's log before Terragrunt starts: %v, want it named", err)
				}
				in.OnStart(runner.Started{Pid: 4242})
				if _, err := os.Stat(in.LogFile.Name()); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the read's log once Terragrunt started: %v, want its name gone", err)
				}
			}}

			_, err := lister(s, f, nil, rec).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

			if !errors.Is(err, tt.err) || len(f.read) != 1 {
				t.Fatalf("Outputs() error = %v, reading %d; want %v, read once", err, len(f.read), tt.err)
			}
			if _, err := os.Stat(f.read[0].Dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the read's folder once it ended: %v, want it gone", err)
			}
		})
	}
}

// A state folder the read can't make its folder in fails it as it would a
// start, before Terragrunt runs: no *lists.ReadError.
func TestOutputsFailWithAStateFolderTheyCantUse(t *testing.T) {
	s := &surveyor{read: start.Read{Input: terragrunt.RunInput{Root: root, Units: []terragrunt.Unit{{Path: prodAPI}}}}}
	notAFolder := filepath.Join(t.TempDir(), "state")
	if err := os.WriteFile(notAFolder, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := &tg{}

	_, err := lister(s, f, nil, record.Config{Dir: notAFolder}).Outputs(t.Context(), start.SurveyInput{Cwd: root, Target: "."})

	_, read := errors.AsType[*lists.ReadError](err)
	if kind, _ := errkind.Of(err); err == nil || read || kind != errkind.KindState || len(f.read) != 0 {
		t.Errorf("Outputs() = %v, kind %q, reading %d; want the state folder's error, no *lists.ReadError, reading nothing", err, kind, len(f.read))
	}
}
