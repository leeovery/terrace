package start_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// 2.5.2: each unit's account comes back with the run, as the guard files
// above the units name it, for the run's process to check before it
// applies.
func TestStartGivesEachUnitsAccount(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, toolsCI)

	started := w.started(t, config.VerbPlan, ".")

	got := started.Accounts[prodAPI]
	want := account.Account{Name: "acme-prod", Dir: path("acme-prod"), File: path("acme-prod/account.hcl"), ID: accountIDs["acme-prod"]}
	if got != want {
		t.Errorf("Started.Accounts[%s] = %+v, want %+v", prodAPI, got, want)
	}
	if a, ok := started.Accounts[toolsCI]; ok {
		t.Errorf("Started.Accounts[%s] = %+v, want none: no guard file is above it", toolsCI, a)
	}
}

// The run's records come back as Start opened them, so its process opens
// the same ones again.
func TestStartGivesTheRunsRecords(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)

	started := w.started(t, config.VerbApply, "acme-prod/production")

	got := started.Records
	wantID := repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}
	if got.Dir != w.state || got.Identity != wantID || got.LongestPlanExpiry != config.DefaultPlanExpiry || got.Host != here {
		t.Errorf("Started.Records = %+v, want %s, %+v, the default expiry and this host", got, w.state, wantID)
	}
}

// 4.1.9: the run's input is encoded from the run as its checks leave it,
// before it has a code, and its record keeps what was encoded.
func TestStartKeepsTheRunsInputInItsRecord(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	var given start.Started
	s := w.starter()
	s.Input = func(_ context.Context, started start.Started) ([]byte, error) {
		given = started
		return []byte("the run's input"), nil
	}

	started, err := s.Start(t.Context(), start.Input{Verb: config.VerbApply, Target: "acme-prod/production", Cwd: w.root, By: seam.ByAgent})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(func() { _ = started.Lease.Close() })

	if given.Run != nil || given.Root != w.root || !reflect.DeepEqual(given.Units, started.Units) || given.Policy.Tier != "production" {
		t.Errorf("Input was given %+v, want the run before its record, as Start gives it", given)
	}
	if got, err := started.Run.Input(); err != nil || string(got) != "the run's input" {
		t.Errorf("the record's input = %q, %v, want what Input encoded", got, err)
	}
}

// 4.1.2: a run whose input can't be encoded gets no code and no record.
func TestStartRefusesARunWhoseInputFails(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	failure := errors.New("the delete sign-in can't be read")
	s := w.starter()
	s.Input = func(context.Context, start.Started) ([]byte, error) { return nil, failure }

	_, err := s.Start(t.Context(), start.Input{Verb: config.VerbApply, Target: "acme-prod/production", Cwd: w.root, By: seam.ByAgent})

	if !errors.Is(err, failure) {
		t.Errorf("Start() error = %v, want the input's failure", err)
	}
	if runs := w.runs(t); len(runs) != 0 {
		t.Errorf("the records hold %d runs, want none", len(runs))
	}
}

// 4.7.3: a plan whose offer the apply's tiers refuse records why, so a view
// can say so: the refusal's kind, and the tiers and units it names.
func TestStartRecordsWhyAPlansOfferIsRefused(t *testing.T) {
	first, second := path("acme-prod/first/app"), path("acme-prod/second/app")
	tests := []struct {
		name   string
		units  []unit.Path
		target string
		want   *seam.OfferRefused
	}{
		{
			"a tier that never applies", []unit.Path{legacyDNS, prodAPI}, ".",
			&seam.OfferRefused{Kind: errkind.KindNever, Tiers: []config.TierName{"legacy"}, Units: []unit.Path{legacyDNS}},
		},
		{
			"a unit with no account", []unit.Path{toolsCI}, toolsCI.String(),
			&seam.OfferRefused{Kind: errkind.KindNoAccount, Units: []unit.Path{toolsCI}},
		},
		{
			"apply profiles that differ", []unit.Path{first, second}, "acme-prod",
			&seam.OfferRefused{Kind: errkind.KindProfiles, Units: []unit.Path{first, second}},
		},
		{"an offer that stands", []unit.Path{prodAPI}, prodAPI.String(), nil},
	}
	// applyProfiles are two tiers that name a profile for their applies
	// alone, each its own, so their units plan as one and would apply as
	// two.
	const applyProfiles = estate +
		"\ntier \"first\" {\n  match         = [\"*/first/**\"]\n  apply_profile = \"first-apply\"\n}\n" +
		"\ntier \"second\" {\n  match         = [\"*/second/**\"]\n  apply_profile = \"second-apply\"\n}\n"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, applyProfiles)
			w.discover(tt.units...)

			started := w.started(t, config.VerbPlan, tt.target)

			st, err := started.Run.State(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(st.OfferRefused, tt.want) {
				t.Errorf("the recorded offer's refusal = %+v, want %+v", st.OfferRefused, tt.want)
			}
		})
	}
}

// An apply has no offer, so nothing refuses one.
func TestStartRecordsNoOfferRefusedForAnApply(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sandboxApp)

	started := w.started(t, config.VerbApply, sandboxApp.String())

	st, err := started.Run.State(t.Context())
	if err != nil || st.OfferRefused != nil || !slices.Equal(st.UnitPaths(), []unit.Path{sandboxApp}) {
		t.Errorf("the recorded start = %+v, %v, want no offer refused", st.RunStarted, err)
	}
}
