package cli

import (
	"encoding/json/jsontext"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// The shapes of the lists that no run holds (spec 3.4.13 to 3.4.15), under
// the same promises as shapes.go's: every field documented, and pinned by
// a golden.

// outputsJSON is output --json (3.4.15).
type outputsJSON struct {
	// Units are the units read, in the order a run takes them.
	Units []unitOutputsJSON `json:"units"`
	// Excluded are the units whose exclude blocks leave them out of output,
	// which aren't read.
	Excluded []unit.Path `json:"excluded"`
}

// unitOutputsJSON is a unit's outputs.
type unitOutputsJSON struct {
	Unit unit.Path `json:"unit"`
	// Outputs are its outputs by name, {} where it has none.
	Outputs map[string]outputJSON `json:"outputs"`
}

// outputJSON is an output.
type outputJSON struct {
	// Sensitive is true for an output its config marks sensitive.
	Sensitive bool `json:"sensitive"`
	// Value is the output's value. Optional: absent where it's sensitive.
	Value jsontext.Value `json:"value,omitzero"`
}

// unitsJSON is ls --json (3.4.14).
type unitsJSON struct {
	// Units are the units under the path, in the order a run takes them.
	Units []listedUnitJSON `json:"units"`
}

// listedUnitJSON is a unit as ls lists it.
type listedUnitJSON struct {
	Unit unit.Path `json:"unit"`
	// Tier is the tier its path takes (2.3.5).
	Tier config.TierName `json:"tier"`
	// Excluded is true where its exclude block leaves it out of a plan
	// (2.6.4).
	Excluded bool `json:"excluded"`
	// LastApply is the newest kept run's apply of it. Optional: absent
	// where no kept run applied it; runs are kept 30 days (10.3.3).
	LastApply *lastApplyJSON `json:"last_apply,omitzero"`
	// Drift is what its newest plan found changed outside its management,
	// which an apply would put back (7.3.7). Optional: absent where that
	// plan found none, or an apply of it since has put it back.
	Drift *driftJSON `json:"drift,omitzero"`
	// Runs are the runs under way over it, newest first.
	Runs []holdingJSON `json:"runs"`
}

// lastApplyJSON is a unit's apply: when, by which run and its verb, and
// how that run ended, or where it stands while it's under way (3.4.4).
type lastApplyJSON struct {
	At    time.Time   `json:"at"`
	Run   seam.Code   `json:"run"`
	Verb  config.Verb `json:"verb"`
	State seam.State  `json:"state"`
}

// driftJSON is a unit's drift: the resources' addresses, and the run whose
// plan found them, and when.
type driftJSON struct {
	Resources []string  `json:"resources"`
	Run       seam.Code `json:"run"`
	At        time.Time `json:"at"`
}

// holdingJSON is a run under way over a unit.
type holdingJSON struct {
	Code  seam.Code   `json:"code"`
	Verb  config.Verb `json:"verb"`
	State seam.State  `json:"state"`
	// Totals count the unit's changes in the run's latest plan. Optional:
	// absent before it plans, and where its plan changes nothing in the
	// unit.
	Totals *seam.Totals `json:"totals,omitzero"`
}

// accountsJSON is accounts --json (3.4.13).
type accountsJSON struct {
	// Accounts are the repo's accounts, in the order their units come:
	// with the account guard set, each folder that holds its file, once for
	// each profile its units plan with; without it, each profile the units'
	// tiers plan with (2.5.6).
	Accounts []accountJSON `json:"accounts"`
}

// accountJSON is an account.
type accountJSON struct {
	// Name is the account's. Optional: absent without the account guard.
	Name account.Name `json:"name,omitzero"`
	// ID is the account its guard file names, or without the guard, the one
	// its profile reaches. Optional: absent without the guard where it's
	// signed out.
	ID account.ID `json:"id,omitzero"`
	// Profile is the profile its units plan with, its everyday one.
	// Optional: absent where they use the environment's own credentials
	// (6.1.3).
	Profile config.ProfileName `json:"profile,omitzero"`
	// Tiers are the tiers its units take.
	Tiers []config.TierName `json:"tiers"`
	// SignedIn is whether its credentials work.
	SignedIn bool `json:"signed_in"`
	// SignedInUntil is when its sign-in ends. Optional: absent where it
	// isn't known, as for credentials of no sign-in, or a sign-in that
	// renews itself (3.4.21).
	SignedInUntil time.Time `json:"signed_in_until,omitzero"`
	// SignInRenews is true for an Identity Center sign-in through an
	// sso-session, which renews itself, so has no end to give.
	SignInRenews bool `json:"sign_in_renews"`
	// ExpiredAt is when a sign-in that has ended ended. Optional.
	ExpiredAt time.Time `json:"expired_at,omitzero"`
	// Login is the command that signs it in (6.3.5). Optional: absent where
	// no sign-in terrace knows of gives its credentials.
	Login string `json:"login,omitzero"`
	// DeleteSignin is its delete sign-in: profile, and set_up, whether the
	// AWS config sets it up (5.7.1, 6.4.6). Optional: absent where its
	// tiers name none.
	DeleteSignin *deleteSigninJSON `json:"delete_signin,omitzero"`
	// CanDelete is whether its everyday credentials can delete, so the
	// agent could delete without the person's sign-in (5.7.2): true, false,
	// or null where terrace couldn't check.
	CanDelete *bool `json:"can_delete"`
	// Unchecked is why can_delete is null: reason, one of "no_gate" (no
	// tier of its has a human approve, so it isn't asked), "signed_out",
	// "account_mismatch" (detail: the account its credentials reach),
	// "denied" (AWS refused terrace a question; detail: the action or
	// code), "missing_context", "no_role", "principal" or "sign_in"; and
	// detail, what about. Optional.
	Unchecked *uncheckedJSON `json:"unchecked,omitzero"`
	// Deleters are what can delete, where can_delete is true: permission
	// sets, or a role or user. Optional.
	Deleters []string `json:"deleters,omitzero"`
	// CheckedAt is when the cloud was asked, kept up to a day (5.7.3).
	// Optional: absent where it wasn't.
	CheckedAt time.Time `json:"checked_at,omitzero"`
}

type deleteSigninJSON struct {
	Profile config.ProfileName `json:"profile"`
	SetUp   bool               `json:"set_up"`
}

type uncheckedJSON struct {
	Reason lists.UncheckedReason `json:"reason"`
	Detail string                `json:"detail,omitzero"`
}

// outputs is o as output --json gives it.
func (shapes) outputs(o lists.Outputs) outputsJSON {
	j := outputsJSON{Units: make([]unitOutputsJSON, len(o.Units)), Excluded: o.Excluded}
	if j.Excluded == nil {
		j.Excluded = []unit.Path{}
	}
	for i, u := range o.Units {
		outs := make(map[string]outputJSON, len(u.Outputs))
		for _, out := range u.Outputs {
			outs[out.Name] = outputJSON{Sensitive: out.Sensitive, Value: out.Value}
		}
		j.Units[i] = unitOutputsJSON{Unit: u.Unit, Outputs: outs}
	}
	return j
}

// units is units as ls --json gives them.
func (sh shapes) units(units []lists.Unit) unitsJSON {
	j := unitsJSON{Units: make([]listedUnitJSON, len(units))}
	for i, u := range units {
		l := listedUnitJSON{Unit: u.Path, Tier: u.Tier, Excluded: u.Excluded, Runs: make([]holdingJSON, len(u.Holding))}
		if a := u.LastApply; a != nil {
			l.LastApply = &lastApplyJSON{At: sh.at(a.At), Run: a.Run, Verb: a.Verb, State: a.State}
		}
		if d := u.Drift; d != nil {
			l.Drift = &driftJSON{Resources: d.Resources, Run: d.Run, At: sh.at(d.At)}
		}
		for k, h := range u.Holding {
			l.Runs[k] = holdingOf(h)
		}
		j.Units[i] = l
	}
	return j
}

func holdingOf(h runs.Holding) holdingJSON {
	return holdingJSON{Code: h.Run, Verb: h.Verb, State: h.State, Totals: h.Totals}
}

// accounts is accounts as accounts --json gives them.
func (sh shapes) accounts(accounts []lists.Account) accountsJSON {
	j := accountsJSON{Accounts: make([]accountJSON, len(accounts))}
	for i, a := range accounts {
		l := accountJSON{
			Name: a.Name, ID: a.ID, Profile: a.Profile, Tiers: a.Tiers,
			SignedIn: a.Login.SignedIn, SignedInUntil: sh.at(a.Login.Until), SignInRenews: a.Login.Renews,
			ExpiredAt: sh.at(a.Login.ExpiredAt), Login: a.Login.Command,
			CanDelete: canDelete(a.Write.CanDelete), Deleters: a.Write.Deleters, CheckedAt: sh.at(a.Write.CheckedAt),
		}
		if a.DeleteSignin != nil {
			l.DeleteSignin = &deleteSigninJSON{Profile: a.DeleteSignin.Profile, SetUp: a.DeleteSignin.SetUp}
		}
		if a.Write.Unchecked.Reason != "" {
			l.Unchecked = &uncheckedJSON{Reason: a.Write.Unchecked.Reason, Detail: a.Write.Unchecked.Detail}
		}
		j.Accounts[i] = l
	}
	return j
}

// canDelete is the check's answer as JSON's: nil where it couldn't tell,
// or wasn't asked.
func canDelete(c cloud.CanDelete) *bool {
	switch c {
	case cloud.CanDeleteYes, cloud.CanDeleteNo:
		yes := c == cloud.CanDeleteYes
		return &yes
	case cloud.CanDeleteUnknown:
	}
	return nil
}
