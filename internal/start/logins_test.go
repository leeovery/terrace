package start_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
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
		{"5.1.3 a destroy waiting for a person, its plan's alone, the sign-in approval's", estate, config.VerbDestroy, sharedDNS, map[cloud.Credentials]int{
			profile("acme-shared"): 1, profile("acme-shared-apply"): 0, profile("acme-shared-delete"): 0,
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

// 5.1.3, 6.1.1: a destroy that waits for a person never uses its apply
// profile, so one signed out doesn't refuse it.
func TestStartDestroysWithItsApplyProfileSignedOutWhereAPersonApproves(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sharedDNS)
	w.cloud.SignOut(profile("acme-shared-apply"))

	if _, err := w.start(t, config.VerbDestroy, sharedDNS.String()); err != nil {
		t.Errorf("Start(destroy %s) with its apply profile signed out error = %v, want it started", sharedDNS, err)
	}
}
