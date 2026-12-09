package cli

import (
	"encoding/json/jsontext"
	"errors"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// The shapes of the lists that no run holds (spec 3.4.13 to 3.4.15), under
// the same promises as shapes.go's: every field documented, and pinned by
// a golden.

// outputsJSON is output --json (3.4.15).
type outputsJSON struct {
	// Units are each unit under the target, in the order its find gave
	// them, with its read.
	Units []unitOutputsJSON `json:"units"`
}

// unitOutputsJSON is a unit's read.
type unitOutputsJSON struct {
	Unit unit.Path `json:"unit"`
	// Result is how its read ended, in Terragrunt's report's words:
	// "succeeded", "failed", "excluded" (Terragrunt left it out, as its
	// exclude block or a dependent's says), or another the report gives.
	Result terragrunt.Status `json:"result"`
	// Reason is why, in the report's words, as "exclude block" or "run
	// error". Optional.
	Reason terragrunt.Reason `json:"reason,omitzero"`
	// Cause is Terragrunt's own account of a failure. Optional.
	Cause string `json:"cause,omitzero"`
	// Diagnostic are the lines OpenTofu or Terraform wrote to its stderr,
	// verbatim. Optional.
	Diagnostic []string `json:"diagnostic,omitzero"`
	// Outputs are its outputs by name, {} where it has none. Optional:
	// absent where its read didn't succeed, or its outputs couldn't be
	// read.
	Outputs map[string]outputJSON `json:"outputs,omitzero"`
	// Unreadable is why its read succeeded but its outputs couldn't be
	// read: "json", JSON terrace can't read; "cut", outputs Terragrunt's
	// log cut a character in, whose bytes are gone; "empty", nothing
	// printed. Optional.
	Unreadable string `json:"unreadable,omitzero"`
}

// unreadableOutputs is why err, a read's, holds no outputs, as output
// --json gives it: empty where it holds them.
func unreadableOutputs(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, terragrunt.ErrCutOutputs):
		return "cut"
	case errors.Is(err, terragrunt.ErrNoOutputsPrinted):
		return "empty"
	}
	return "json"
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
	// Units are the units under the path, in the order its find gave them.
	Units []listedUnitJSON `json:"units"`
}

// listedUnitJSON is a unit as ls lists it.
type listedUnitJSON struct {
	Unit unit.Path `json:"unit"`
	// Tier is the tier its path takes (2.3.5).
	Tier config.TierName `json:"tier"`
	// Excluded is Terragrunt's leaving it out of the newest kept run over
	// it: reason, in its report's words, and run, that run's code; null
	// where that run took it, or no kept run is over it.
	Excluded *excludedJSON `json:"excluded"`
	// LastApply is the newest kept run's apply of it, a run that found it
	// unchanged as it applied among them (4.3.3). Optional: absent where no
	// kept run applied it; runs are kept 30 days (10.3.3).
	LastApply *lastApplyJSON `json:"last_apply,omitzero"`
	// Drift is what its newest plan found changed outside its management,
	// which an apply would put back (7.3.7). Optional: absent where that
	// plan found none, or an apply of it since has put it back.
	Drift *driftJSON `json:"drift,omitzero"`
	// Runs are the runs that hold it against other applies and destroys
	// (4.2.3), newest first.
	Runs []holdingJSON `json:"runs"`
}

type excludedJSON struct {
	Reason string    `json:"reason"`
	Run    seam.Code `json:"run"`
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

// holdingJSON is a run that holds a unit.
type holdingJSON struct {
	Code seam.Code `json:"code"`
	// Verb and State are the run's. Optional: absent where its record
	// can't be read to its start, as unreadable says.
	Verb  config.Verb `json:"verb,omitzero"`
	State seam.State  `json:"state,omitzero"`
	// Totals count the unit's changes in the run's latest plan. Optional:
	// absent before it plans, and where its plan changes nothing in the
	// unit.
	Totals *seam.Totals `json:"totals,omitzero"`
	// Unreadable is why the run's record can't be read in full, as a
	// run's unreadable is: such a run holds what its start names while
	// its process lives, or where even its start can't be read, every
	// unit. Optional.
	Unreadable *unreadableJSON `json:"unreadable,omitzero"`
}

// accountsJSON is accounts --json (3.4.13).
type accountsJSON struct {
	// Accounts are the repo's accounts, in the order their units come:
	// with the account guard set, each folder that holds its file; without
	// it, each everyday profile the units' tiers name (2.5.6).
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
	// Tiers are the tiers its units take.
	Tiers []config.TierName `json:"tiers"`
	// SignedIn is whether its profiles' credentials work: false where any
	// profile's are signed out, true where every one's are signed in, and
	// null where a login couldn't be told.
	SignedIn *bool `json:"signed_in"`
	// CanDelete is whether its everyday credentials can delete, so the
	// agent could delete without the person's sign-in (5.7.2): true where
	// any of its profiles' can, false where every one checked can't, null
	// where one couldn't be checked, or no tier of its has a human approve.
	CanDelete *bool `json:"can_delete"`
	// Profiles are the everyday profiles its tiers plan and apply with.
	Profiles []profileJSON `json:"profiles"`
	// DeleteSignins are the delete sign-ins its tiers name: profile, and
	// set_up, whether the AWS config sets it up (5.7.1, 6.4.6).
	DeleteSignins []deleteSigninJSON `json:"delete_sign_ins"`
	// TiersWithoutDeleteSignin are those of its tiers where a human
	// approves that name no delete sign-in (5.1.6): tier, and
	// cannot_approve, what nothing can approve there, "deletes_and_replaces"
	// where a human approves applies, "destroys" where one approves
	// destroys alone. Optional.
	TiersWithoutDeleteSignin []unsignedTierJSON `json:"tiers_without_delete_sign_in,omitzero"`
}

type unsignedTierJSON struct {
	Tier          config.TierName    `json:"tier"`
	CannotApprove lists.Unapprovable `json:"cannot_approve"`
}

// profileJSON is an everyday profile, its login and its write-access
// check.
type profileJSON struct {
	// Profile is the profile. Optional: absent for the environment's own
	// credentials, where a tier names none (6.1.3).
	Profile config.ProfileName `json:"profile,omitzero"`
	// Phases are the phases its tiers name it for: "plan", "apply".
	Phases []config.Phase `json:"phases"`
	// SignedIn is whether its credentials work: null where its login
	// couldn't be told, as login_unchecked says.
	SignedIn *bool `json:"signed_in"`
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
	// Reaches is the account its credentials reach, where it isn't the one
	// the account guard expects (2.5.3). Optional.
	Reaches account.ID `json:"reaches,omitzero"`
	// LoginUnchecked is why its login couldn't be told, signed_in null:
	// reason "out_of_reach", and detail, the question's error; or
	// "environment_empty", with no account guard an environment that holds
	// no credentials, the estate's own config choosing them (6.3.6).
	// Optional.
	LoginUnchecked *uncheckedJSON `json:"login_unchecked,omitzero"`
	// CanDelete is whether it can delete: true, false, or null where
	// terrace couldn't check.
	CanDelete *bool `json:"can_delete"`
	// Unchecked is why can_delete is null: reason, one of "no_gate" (no
	// tier that names it has a human approve, so it isn't asked),
	// "signed_out", "account_mismatch" (detail: the account its credentials
	// reach), "out_of_reach" (the check failed; detail: its error),
	// "environment_empty" (its login reads so), "denied"
	// (AWS refused terrace a question; detail: the action or code),
	// "missing_context", "no_role", "principal" or "sign_in"; and detail,
	// what about. Optional.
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

// outputs is reads as output --json gives them.
func (shapes) outputs(reads []terragrunt.UnitOutputs) outputsJSON {
	j := outputsJSON{Units: make([]unitOutputsJSON, len(reads))}
	for i, r := range reads {
		u := unitOutputsJSON{
			Unit: r.Unit, Result: r.Status, Reason: r.Reason, Cause: r.Cause, Diagnostic: r.Diagnostic, Unreadable: unreadableOutputs(r.Err),
		}
		if r.Outputs != nil {
			u.Outputs = make(map[string]outputJSON, len(r.Outputs))
			for _, out := range r.Outputs {
				u.Outputs[out.Name] = outputJSON{Sensitive: out.Sensitive, Value: out.Value}
			}
		}
		j.Units[i] = u
	}
	return j
}

// units is units as ls --json gives them.
func (sh shapes) units(units []lists.Unit) unitsJSON {
	j := unitsJSON{Units: make([]listedUnitJSON, len(units))}
	for i, u := range units {
		l := listedUnitJSON{Unit: u.Path, Tier: u.Tier, Runs: make([]holdingJSON, len(u.Holding))}
		if x := u.Excluded; x != nil {
			l.Excluded = &excludedJSON{Reason: x.Reason, Run: x.Run}
		}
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
	return holdingJSON{Code: h.Run, Verb: h.Verb, State: h.State, Totals: h.Totals, Unreadable: unreadableOf(h.Unreadable)}
}

// accounts is accounts as accounts --json gives them.
func (sh shapes) accounts(accounts []lists.Account) accountsJSON {
	j := accountsJSON{Accounts: make([]accountJSON, len(accounts))}
	for i, a := range accounts {
		l := accountJSON{
			Name: a.Name, ID: a.ID, Tiers: a.Tiers, SignedIn: accountSignedIn(a), CanDelete: canDelete(a.CanDelete()),
			Profiles: make([]profileJSON, len(a.Profiles)), DeleteSignins: make([]deleteSigninJSON, len(a.DeleteSignins)),
		}
		for k, p := range a.Profiles {
			l.Profiles[k] = sh.profile(p)
		}
		for k, d := range a.DeleteSignins {
			l.DeleteSignins[k] = deleteSigninJSON{Profile: d.Profile, SetUp: d.SetUp()}
		}
		for _, u := range a.Unsigned {
			l.TiersWithoutDeleteSignin = append(l.TiersWithoutDeleteSignin, unsignedTierJSON{Tier: u.Tier, CannotApprove: u.Unapprovable})
		}
		j.Accounts[i] = l
	}
	return j
}

func (sh shapes) profile(p lists.Profile) profileJSON {
	j := profileJSON{
		Profile: p.Profile, Phases: p.Phases,
		SignedIn: loginSignedIn(p.Login), SignedInUntil: sh.at(p.Login.Until), SignInRenews: p.Login.Renews,
		ExpiredAt: sh.at(p.Login.ExpiredAt), Login: p.Login.Command, Reaches: p.Login.Reaches,
		CanDelete: canDelete(p.Write.CanDelete), Deleters: p.Write.Deleters, CheckedAt: sh.at(p.Write.CheckedAt),
	}
	j.LoginUnchecked = uncheckedOf(p.Login.Unchecked)
	j.Unchecked = uncheckedOf(p.Write.Unchecked)
	return j
}

// accountSignedIn is whether a is signed in as JSON's: nil where that
// isn't told.
func accountSignedIn(a lists.Account) *bool {
	signedIn, told := a.SignedIn()
	if !told {
		return nil
	}
	return &signedIn
}

// loginSignedIn is whether l's credentials work as JSON's: nil where l
// couldn't be told.
func loginSignedIn(l lists.Login) *bool {
	if !l.Told() {
		return nil
	}
	return &l.SignedIn
}

// uncheckedOf is u as JSON's, nil where there's no reason.
func uncheckedOf(u lists.Unchecked) *uncheckedJSON {
	if u.Reason == "" {
		return nil
	}
	return &uncheckedJSON{Reason: u.Reason, Detail: u.Detail}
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
