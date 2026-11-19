package cli

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/unit"
)

// The shapes --json prints (spec 3.4). Every field is a promise: once
// released it keeps its meaning (3.4.17), so each is documented here, and
// the goldens under testdata pin them. Every document is one object (3.4.1).
// Times are RFC 3339 with their offset, in the local zone, to the second;
// durations are seconds, a number; unit paths are slash paths from the
// repo's root, "." for the root. A list is [] where it holds nothing, and
// a field marked optional is absent where it doesn't apply. No field holds
// the log, a colour, a style or a width, and no field holds a value the
// plan marks sensitive (3.4.2): an attribute that's sensitive has
// "sensitive": true and no before or after.
//
// The facts below a run's top level are the record's own, as the run's
// events hold them:
//
//   - A flag (3.4.8): level ("red", "amber", "note" or "error"); kind;
//     optional address, deposed (the deposed object's key) and unit; and
//     the facts its words come from, each optional: forced_by (the
//     attributes that force a replacement), holds_data (the resource holds
//     data), then (what a moved or imported resource does next), from (the
//     address a moved resource had), wait (reason, and from: the units a
//     unit waits on), mocks (units and folders: where mock outputs came
//     from), count (a folded count) and diagnostic (OpenTofu's lines,
//     verbatim, for an error flag).
//   - totals (3.4.9): add, change, replace, destroy, import, move and forget
//     (removed from state), each a count.
//   - A change (3.4.9): kind; address; optional deposed, from (the address a
//     moved resource had), imports (true where it's imported), why (the
//     plan's reason for it) and attributes.
//   - An attribute (3.4.12): name; optional before and after, each the
//     value as JSON; optional why (why it changes, such as forcing a
//     replacement); sensitive; known_after_apply.
//   - A result (3.4.10, 3.4.18): unit; outcome ("applied", "failed",
//     "skipped", "not_reached", "cancelled" or "unknown": may have
//     applied); round; optional duration; applied and planned (the changes
//     it applied, of how many); and, each optional: needs (the failed unit
//     a skipped unit needed), unreached (how the run ended before its
//     round), mocks (the mock outputs from outside the run that kept it
//     from applying), account_mismatch (expected, found and profile: the
//     account guard holding it back), not_applied (the changes that didn't
//     apply), standing (the resources that stand as they were) and
//     diagnostic (OpenTofu's lines, verbatim, where it failed).
//   - An excluded unit: unit, and reason.

// runJSON is a run (3.4.3).
type runJSON struct {
	// Code is the run's code, such as "k7f2" (4.1.3).
	Code seam.Code `json:"code"`
	// Verb is "plan", "apply" or "destroy". Optional for a run whose record
	// can't be read, as are the fields up to Watch.
	Verb config.Verb `json:"verb,omitzero"`
	// Target is the folder the run was started on.
	Target unit.Path `json:"target,omitzero"`
	// Flags are the flags it was started with (3.2): with_deps, local and
	// affected, each true or false.
	Flags *seam.Flags `json:"flags,omitzero"`
	// Tier is the strictest tier across its units (2.4).
	Tier config.TierName `json:"tier,omitzero"`
	// By is who started it: "agent" or "you" (4.1.7).
	By seam.By `json:"by,omitzero"`
	// StartedAt is when it started.
	StartedAt time.Time `json:"started_at,omitzero"`
	// State is where it stands (3.4.4): "planning", "planned" (a plan whose
	// offer stands), "waiting" (for the click), "signing_in" (for the delete
	// sign-in), "applying", "destroying", "cancelling", "done", "failed",
	// "cancelled", "rejected" or "expired".
	State seam.State `json:"state,omitzero"`
	// Needs is what the round's approval needs: "none", "click" or
	// "click_and_signin". Optional: absent while it isn't known yet, as
	// before a run's plan in a tier that asks.
	Needs seam.Need `json:"needs,omitzero"`
	// Round is the round the run is in, of the Rounds it has so far.
	Round  int `json:"round"`
	Rounds int `json:"rounds"`
	// ExpiresAt is when the round's plan expires. Optional: present while a
	// plan is live.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// EndedAt is when the run ended. Optional: present once it has.
	EndedAt time.Time `json:"ended_at,omitzero"`
	// Watch is the command that follows the run.
	Watch string `json:"watch"`
	// Next are the steps that follow its close, in order, each a lead and
	// the command that takes it; [] for a run that's live, and for a plan
	// that ended with nothing to apply.
	Next []stepJSON `json:"next"`
	// OfferRefused is why a plan's offer can't be taken: kind (an error's
	// kind: "never", "no_account" or "profiles"), and, each optional, tiers
	// (those that never allow the apply) and units (those it names).
	// Optional: present for a plan whose apply its tiers would refuse.
	OfferRefused *seam.OfferRefused `json:"offer_refused,omitzero"`
	// StoppedWhile is what the run was doing when its process stopped
	// without closing it, which closed it as failed (4.6.6). Optional.
	StoppedWhile seam.State `json:"stopped_while,omitzero"`
	// Unreadable is why the run's record can't be read in full, such as a
	// later terrace's writing. Optional: present for such a run alone, which
	// gives what can be read of it.
	Unreadable string `json:"unreadable,omitzero"`
	// Summary is the latest round's plan, summed up. Optional: present once
	// the run has planned, where the command gives it (3.4.6, 3.4.11).
	Summary *summaryJSON `json:"summary,omitzero"`
	// Results are each unit's outcome. Optional: present once the run has
	// ended with its results (3.4.10).
	Results []seam.Result `json:"results,omitzero"`
}

// stepJSON is a next step: what it's for, and the command that takes it,
// to run as it is.
type stepJSON struct {
	Lead    string `json:"lead"`
	Command string `json:"command"`
}

// summaryJSON is a round's plan summed up (3.4.7), without compact until
// the terminal views come (13.2.4).
type summaryJSON struct {
	// Round is the round it plans.
	Round int `json:"round"`
	// PlannedAt is when it was planned.
	PlannedAt time.Time `json:"planned_at"`
	// ExpiresAt is when the plan expires. Optional: absent for a plan with
	// no changes.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// Needs is what applying it needs: "none", "click" or
	// "click_and_signin".
	Needs seam.Need `json:"needs"`
	// Flags are what the plan calls out, most severe first.
	Flags []seam.Flag `json:"flags"`
	// Totals count its changes by kind.
	Totals seam.Totals `json:"totals"`
	// DestroyedOrReplaced are the changes that delete a resource:
	// replacements first, then destroys, each in the units' order.
	DestroyedOrReplaced []deletionJSON `json:"destroyed_or_replaced"`
	// Units are the units with changes, in run order.
	Units []unitChangesJSON `json:"units"`
	// Unchanged are the units the plan changes nothing in.
	Unchanged []unit.Path `json:"unchanged"`
	// Excluded are the units left out of the run, each with why.
	Excluded []seam.UnitExcluded `json:"excluded"`
	// Notes are the agent's notes on the run, oldest first (9.3).
	Notes []noteJSON `json:"notes"`
}

// deletionJSON is a change that deletes a resource.
type deletionJSON struct {
	Unit unit.Path `json:"unit"`
	// Kind is "replace" or "destroy".
	Kind    seam.ChangeKind `json:"kind"`
	Address string          `json:"address"`
	// Deposed is the deposed object's key. Optional.
	Deposed string `json:"deposed,omitzero"`
	// Why is the plan's reason for it. Optional.
	Why seam.ActionReason `json:"why,omitzero"`
}

// unitChangesJSON is a unit's changes in a round's plan (3.4.9).
type unitChangesJSON struct {
	Unit unit.Path `json:"unit"`
	// Name is the unit's name as views show it (2.7).
	Name   string      `json:"name"`
	Totals seam.Totals `json:"totals"`
	// Changes are its resources' changes, each with the attributes that
	// change.
	Changes []seam.Change `json:"changes"`
	// Outputs are the names of the outputs that change.
	Outputs []string `json:"outputs"`
}

// noteJSON is the agent's note (9.3).
type noteJSON struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// runsJSON is runs --json (3.4.11): today's runs, newest first, each
// without its summary.
type runsJSON struct {
	Runs []runJSON `json:"runs"`
}

// unitShowJSON is show <code> <unit> --json (3.4.12): the unit's part in
// the latest round that planned it.
type unitShowJSON struct {
	Code seam.Code `json:"code"`
	Unit unit.Path `json:"unit"`
	Name string    `json:"name"`
	// Round is the round that planned it, 0 where none has yet.
	Round int `json:"round"`
	// Flags are the round's flags on the unit itself, not on one of its
	// resources.
	Flags []seam.Flag `json:"flags"`
	// Resources are the resources it changes, each with the attributes that
	// change.
	Resources []resourceJSON `json:"resources"`
	// Outputs are the names of the outputs that change.
	Outputs []string `json:"outputs"`
}

// resourceShowJSON is show <code> <address> --json (3.4.12): one resource,
// with every attribute, before and after.
type resourceShowJSON struct {
	Code  seam.Code `json:"code"`
	Unit  unit.Path `json:"unit"`
	Name  string    `json:"name"`
	Round int       `json:"round"`
	// Resource is the resource, every attribute among its attributes.
	Resource resourceJSON `json:"resource"`
}

// resourceJSON is a resource's change, with the flags on it.
type resourceJSON struct {
	Kind    seam.ChangeKind `json:"kind"`
	Address string          `json:"address"`
	// Deposed is the deposed object's key. Optional.
	Deposed string `json:"deposed,omitzero"`
	// From is the address a moved resource had. Optional.
	From string `json:"from,omitzero"`
	// Imports is true where the resource is imported. Optional.
	Imports bool `json:"imports,omitzero"`
	// Why is the plan's reason for the change. Optional.
	Why   seam.ActionReason `json:"why,omitzero"`
	Flags []seam.Flag       `json:"flags"`
	// Attributes are the attributes that change, or for one resource in
	// full, every one.
	Attributes []seam.Attribute `json:"attributes"`
}

// errorJSON is a refusal or an error (3.4.16): {"error": {...}}.
type errorJSON struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	// Kind is the refusal's kind (3.4.16, 3.4.19, 3.4.20): "usage",
	// "config", "no_repo", "no_units", "never", "profiles", "overlap",
	// "signed_out", "account_mismatch", "no_account", "version",
	// "not_found", "not_waiting" or "state". Optional: absent for an error
	// of terrace's own, of no kind.
	Kind errkind.Kind `json:"kind,omitzero"`
	// Message says what went wrong, in the words the person reads.
	Message string `json:"message"`
	// Run is the run in the way, without its summary. Optional: present
	// where there is one, as for an overlap.
	Run *runJSON `json:"run,omitzero"`
	// Next are the steps that get past it.
	Next []stepJSON `json:"next"`
}

// shapes builds the shapes in a zone.
type shapes struct {
	zone *time.Location
}

// full is st as a run, with its summary once it has planned.
func (sh shapes) full(st record.RunState) runJSON {
	j := sh.run(st)
	if st.State != "" && st.Summary != nil {
		s := sh.summary(st)
		j.Summary = &s
	}
	return j
}

// run is st as a run, without its summary.
func (sh shapes) run(st record.RunState) runJSON {
	j := runJSON{
		Code:  st.Code,
		Watch: shellword.Join("terrace", "watch", string(st.Code)),
		Next:  []stepJSON{},
	}
	if st.Unreadable != nil {
		j.Unreadable = st.Unreadable.Error()
	}
	if st.State == "" {
		return j
	}
	flags := st.Flags
	j.Verb, j.Target, j.Flags, j.Tier, j.By = st.Verb, st.Target, &flags, st.Tier, st.By
	j.StartedAt, j.State, j.Needs = sh.at(st.StartedAt), st.State, st.Needs
	j.Round, j.Rounds = st.Round, st.Rounds
	j.OfferRefused = st.OfferRefused
	if st.Live() {
		j.ExpiresAt = sh.at(st.ExpiresAt)
	} else {
		j.EndedAt = sh.at(st.EndedAt)
	}
	if st.Finished != nil {
		j.Next = steps(st.Finished.End, st.Finished.Next)
		j.StoppedWhile = st.Finished.StoppedWhile
		j.Results = st.Finished.Results
	}
	return j
}

// summary is the latest round's plan of the run in st, summed up.
func (sh shapes) summary(st record.RunState) summaryJSON {
	s := st.Summary
	names := namesOf(st)
	j := summaryJSON{
		Round: s.Round, PlannedAt: sh.at(s.PlannedAt), ExpiresAt: sh.at(s.ExpiresAt), Needs: s.Needs,
		Flags: s.Flags, Totals: s.Totals(), Unchanged: s.Unchanged, Excluded: s.Excluded,
		DestroyedOrReplaced: []deletionJSON{}, Units: []unitChangesJSON{}, Notes: []noteJSON{},
	}
	for _, d := range s.Deletions() {
		j.DestroyedOrReplaced = append(j.DestroyedOrReplaced, deletionJSON{
			Unit: d.Unit, Kind: d.Change.Kind, Address: d.Change.Address, Deposed: d.Change.Deposed, Why: d.Change.Why,
		})
	}
	for _, u := range s.Units {
		j.Units = append(j.Units, unitChangesJSON{
			Unit: u.Unit, Name: names[u.Unit], Totals: u.Totals(), Changes: u.Changes, Outputs: u.Outputs,
		})
	}
	for _, n := range st.Notes {
		j.Notes = append(j.Notes, noteJSON{Text: n.Text, At: sh.at(n.At)})
	}
	return j
}

// unit is a unit's part in its latest plan.
func (shapes) unit(code seam.Code, p runs.UnitPlan) unitShowJSON {
	j := unitShowJSON{
		Code: code, Unit: p.Unit.Path, Name: p.Unit.Name, Round: p.Round,
		Flags: []seam.Flag{}, Resources: []resourceJSON{}, Outputs: p.Outputs,
	}
	for _, f := range p.Flags {
		if f.Address == "" {
			j.Flags = append(j.Flags, f)
		}
	}
	for _, c := range p.Changes {
		j.Resources = append(j.Resources, resourceOf(c, flagsOn(p.Flags, c)))
	}
	return j
}

// resource is one resource in full.
func (shapes) resource(code seam.Code, r runs.Resource) resourceShowJSON {
	return resourceShowJSON{
		Code: code, Unit: r.Unit.Path, Name: r.Unit.Name, Round: r.Round,
		Resource: resourceOf(r.Change, r.Flags),
	}
}

func resourceOf(c seam.Change, flags []seam.Flag) resourceJSON {
	return resourceJSON{
		Kind: c.Kind, Address: c.Address, Deposed: c.Deposed, From: c.From, Imports: c.Imports, Why: c.Why,
		Flags: flags, Attributes: c.Attributes,
	}
}

// flagsOn are those of flags on the resource c changes.
func flagsOn(flags []seam.Flag, c seam.Change) []seam.Flag {
	var out []seam.Flag
	for _, f := range flags {
		if f.Address == c.Address && f.Deposed == c.Deposed {
			out = append(out, f)
		}
	}
	return out
}

// namesOf are the names of the run's units, by path.
func namesOf(st record.RunState) map[unit.Path]string {
	names := make(map[unit.Path]string, len(st.Units))
	for _, u := range st.Units {
		names[u.Path] = u.Name
	}
	return names
}

// at is t in the shapes' zone, to the second; zero stays zero.
func (sh shapes) at(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.In(sh.zone).Truncate(time.Second)
}

// codec writes the shapes' times as RFC 3339 with their offset, durations
// as seconds, and unit paths as their slash paths.
var codec = json.JoinOptions(
	json.WithMarshalers(json.JoinMarshalers(
		json.MarshalToFunc(func(enc *jsontext.Encoder, t time.Time) error {
			return enc.WriteToken(jsontext.String(t.Format(time.RFC3339)))
		}),
		json.MarshalToFunc(func(enc *jsontext.Encoder, d time.Duration) error {
			return enc.WriteToken(jsontext.Float(d.Seconds()))
		}),
		json.MarshalToFunc(func(enc *jsontext.Encoder, p unit.Path) error {
			return enc.WriteToken(jsontext.String(p.String()))
		}),
	)),
	jsontext.WithIndent("  "),
)

// writeJSON writes v to w as one JSON document and a newline.
func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v, codec)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
