package start_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// 6.3.2, 6.3.3, 2.5.3: a start checks the login of each profile the run
// uses before it asks anything, once each, or of the environment's own
// credentials where the run names none; never the delete sign-in's, which
// is approval's.
func TestStartChecksTheLoginOfEachProfileTheRunUses(t *testing.T) {
	tests := []struct {
		name   string
		config string
		verb   config.Verb
		target unit.Path
		want   map[cloud.Credentials]int
	}{
		{"an apply, its plan's and its apply's", estate, config.VerbApply, prodAPI, map[cloud.Credentials]int{
			profile("acme-prod"): 1, profile("acme-prod-apply"): 1, profile("acme-prod-delete"): 0,
		}},
		{"5.1.3 a destroy waiting for a person, its plan's alone, the sign-in approval's", signedEstate, config.VerbDestroy, sharedDNS, map[cloud.Credentials]int{
			profile("acme-shared"): 1, profile("acme-shared-apply"): 0, profile("acme-shared-delete"): 0,
		}},
		{"5.1.3 a destroy waiting for a person, no sign-in named, its plan's and its apply's", estate, config.VerbDestroy, sharedDNS, map[cloud.Credentials]int{
			profile("acme-shared"): 1, profile("acme-shared-apply"): 1,
		}},
		{"a destroy its tier allows, its plan's and its apply's", estate, config.VerbDestroy, sandboxApp, map[cloud.Credentials]int{
			profile("acme-prod"): 1, profile("acme-prod-apply"): 1,
		}},
		{"a plan, its plan's alone", estate, config.VerbPlan, prodAPI, map[cloud.Credentials]int{
			profile("acme-prod"): 1, profile("acme-prod-apply"): 0,
		}},
		{"6.S3 a run naming no profile, the environment's own", "", config.VerbPlan, prodAPI, map[cloud.Credentials]int{
			cloud.EnvironmentCredentials(): 1, profile("acme-prod"): 0,
		}},
		{"an apply whose phases share credentials, them once", "", config.VerbApply, prodAPI, map[cloud.Credentials]int{
			cloud.EnvironmentCredentials(): 1,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			w.discover(tt.target)

			w.started(t, tt.verb, tt.target.String())

			for c, want := range tt.want {
				if got := w.cloud.IdentityCalls(c); got != want {
					t.Errorf("Start(%s %s) checked %s %d times, want %d", tt.verb, tt.target, c, got, want)
				}
			}
		})
	}
}

// 2.5.3: the guard asks whose credentials a profile holds once, however
// many of the run's units are in its account.
func TestStartAsksOnceForAnAccountsUnits(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)

	w.started(t, config.VerbPlan, "acme-prod/production")

	if got := w.cloud.IdentityCalls(profile("acme-prod")); got != 1 {
		t.Errorf("Start() of two units in acme-prod asked for acme-prod's identity %d times, want once", got)
	}
}

// 5.1.3, 6.1.1: a destroy that waits for a person, in a tier that names a
// delete sign-in, never uses its apply profile, so one signed out doesn't
// refuse it; where the tier names none, the destroy applies under its
// apply profile, so one signed out refuses it.
func TestADestroyAPersonApprovesChecksItsApplyLoginWhereNoSignInIsNamed(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		refused bool
	}{
		{"a delete sign-in named", signedEstate, false},
		{"no delete sign-in named", estate, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			w.discover(sharedDNS)
			w.cloud.SignOut(profile("acme-shared-apply"))

			if _, err := w.start(t, config.VerbDestroy, sharedDNS.String()); (err != nil) != tt.refused {
				t.Errorf("Start(destroy %s) with its apply profile signed out error = %v, want refused %t", sharedDNS, err, tt.refused)
			}
		})
	}
}

// 6.3.3, 6.1.3: with no account guard, a phase whose tiers name no profile
// passes the login check in an environment that holds no credentials at
// all, since the estate's own config chooses them, and a phase naming one
// is checked as ever. The record says which phases run with the
// environment's credentials, and that it held none.
func TestStartPassesAnEmptyEnvironmentWithNoAccountGuard(t *testing.T) {
	tests := []struct {
		name   string
		config string
		want   []record.PhaseFacts
	}{
		{"no profile named", "", []record.PhaseFacts{
			{Phase: config.PhasePlan, EnvironmentEmpty: true}, {Phase: config.PhaseApply, EnvironmentEmpty: true},
		}},
		{"a plan profile named alone", "default {\n  apply        = \"allow\"\n  plan_profile = \"acme-prod\"\n}\n", []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-prod"}, {Phase: config.PhaseApply, EnvironmentEmpty: true},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			w.discover(prodAPI)
			w.cloud.EmptyEnvironment()

			started := w.started(t, config.VerbApply, prodAPI.String())

			facts, err := started.Run.Facts()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(facts.Phases, tt.want) {
				t.Errorf("the recorded phases = %+v, want %+v", facts.Phases, tt.want)
			}
		})
	}
}

// 6.3.3: credentials the environment holds that don't work still refuse
// the run, where nothing names a profile, as an empty environment doesn't.
func TestStartRefusesTheEnvironmentsCredentialsThatDontWork(t *testing.T) {
	w := newWorld(t, "")
	w.discover(prodAPI)
	w.cloud.SignOut(cloud.EnvironmentCredentials())

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	if kind, _ := errkind.Of(err); kind != errkind.KindSignedOut || !errors.Is(err, cloud.ErrExpired) {
		t.Errorf("Start() error = %v, kind %q, want the environment's expired sign-in, %q", err, kind, errkind.KindSignedOut)
	}
}

// 6.3.3, 2.5.3: with the account guard set, an environment that holds no
// credentials refuses a phase naming no profile, since the guard needs an
// identity to check each account against.
func TestStartRefusesAnEmptyEnvironmentUnderTheAccountGuard(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(opsApp)
	w.cloud.EmptyEnvironment()

	_, err := w.start(t, config.VerbPlan, opsApp.String())

	if e, ok := errors.AsType[*cloud.SignedOutError](err); !ok || !e.Credentials.IsEnvironment() || !errors.Is(err, cloud.ErrNoneInEnvironment) {
		t.Errorf("Start() error = %v, want a *cloud.SignedOutError of the environment, which holds no credentials", err)
	}
	if runs := w.runs(t); len(runs) != 0 {
		t.Errorf("Start() refused recorded %d runs, want none", len(runs))
	}
}

// 6.1.3: a command may take the environment's own credentials where its
// repo's config has a tier naming no profile for a phase its verb runs,
// as with no terrace.hcl at all; not where every tier names them, nor
// where there's no repo or config to read, which the command refuses on.
func TestUsesEnvironmentWhereARepoTierNamesNoProfile(t *testing.T) {
	everyNamed := "default {\n  apply         = \"allow\"\n  plan_profile  = \"acme-prod\"\n  apply_profile = \"acme-prod-apply\"\n}\n"
	tests := []struct {
		name   string
		config string
		cwd    func(w *world) string
		want   bool
	}{
		{"the estate, whose default tier names none", estate, func(w *world) string { return w.root }, true},
		{"no terrace.hcl", "", func(w *world) string { return w.root }, true},
		{"every tier naming every profile", everyNamed, func(w *world) string { return w.root }, false},
		{"a terrace.hcl that can't be read", "default {\n", func(w *world) string { return w.root }, false},
		{"no repo", estate, func(w *world) string { return w.base }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			f := w.starter().Finder

			if got := start.UsesEnvironment(t.Context(), f, tt.cwd(w), config.VerbPlan, config.VerbApply); got != tt.want {
				t.Errorf("UsesEnvironment() = %t, want %t", got, tt.want)
			}
		})
	}
}
