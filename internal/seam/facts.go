package seam

import (
	"cmp"
	"encoding/json/jsontext"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit of a run. Events name a unit by its Path; RunStarted gives
// each path the name views show.
type Unit struct {
	// Path is the unit's slash path from the repo's root, which runs compare
	// units by (4.2).
	Path unit.Path `json:"path"`
	// Name is the unit as views show it (decision 32).
	Name string `json:"name"`
}

// Flags are the flags a run was started with (3.2).
type Flags struct {
	WithDeps bool `json:"with_deps"`
	Local    bool `json:"local"`
	Affected bool `json:"affected"`
}

// TierLevels are what each verb that changes needs in a run's tier; a plan
// always runs.
type TierLevels struct {
	Apply   config.Level `json:"apply"`
	Destroy config.Level `json:"destroy"`
}

// For is what verb v needs, as the tier says: a verb it doesn't know needs
// the unknown level, the strictest.
func (l TierLevels) For(v config.Verb) config.Level {
	return config.Tier{Apply: l.Apply, Destroy: l.Destroy}.LevelFor(v)
}

// Change is a resource's change in a plan or an apply (3.4.9).
type Change struct {
	// Kind is what the change does, one kind to a change: an import the
	// same apply changes, replaces or destroys reads as that, and a move that
	// changes the resource reads as a change. Imports and From keep the rest.
	Kind    ChangeKind `json:"kind"`
	Address string     `json:"address"`
	// Deposed is the key of the deposed object the change is to, which
	// create_before_destroy left behind; empty for the resource's current
	// object.
	Deposed string `json:"deposed,omitempty"`
	// From is where a move takes the resource from; Address is where it goes.
	From string `json:"from,omitempty"`
	// Imports is whether the change imports the resource.
	Imports bool `json:"imports,omitzero"`
	// Why is OpenTofu's reason for the action, empty where it gives none.
	Why        ActionReason `json:"why,omitempty"`
	Attributes []Attribute  `json:"attributes,omitempty"`
}

// ForcedBy are the names of the attributes whose change forces the
// replacement.
func (c Change) ForcedBy() []string {
	var names []string
	for _, a := range c.Attributes {
		if a.Why == AttributeWhyForcesReplacement {
			names = append(names, a.Name)
		}
	}
	return names
}

// Attribute is an attribute a change changes (3.4.12).
type Attribute struct {
	Name string `json:"name"`
	// Before and After are the values as the plan's JSON gives them. A
	// sensitive attribute has neither (7.5.1), and one known only after apply
	// has no After.
	Before          jsontext.Value `json:"before,omitzero"`
	After           jsontext.Value `json:"after,omitzero"`
	Why             AttributeWhy   `json:"why,omitzero"`
	Sensitive       bool           `json:"sensitive"`
	KnownAfterApply bool           `json:"known_after_apply"`
}

// Totals count changes by kind (3.4.9).
type Totals struct {
	Add     int `json:"add"`
	Change  int `json:"change"`
	Replace int `json:"replace"`
	Destroy int `json:"destroy"`
	Import  int `json:"import"`
	Move    int `json:"move"`
	Forget  int `json:"forget"`
}

// Count totals changes as OpenTofu's plan does: each by its kind, and an
// import or a move the change makes beside another kind as an import or a
// move too.
func Count(changes []Change) Totals {
	var t Totals
	for _, c := range changes {
		if n := t.count(c.Kind); n != nil {
			*n++
		}
		if c.Imports && c.Kind != ChangeKindImport {
			t.Import++
		}
		if c.From != "" && c.Kind != ChangeKindMove {
			t.Move++
		}
	}
	return t
}

// Of is how many changes of kind k t counts.
func (t Totals) Of(k ChangeKind) int {
	if n := t.count(k); n != nil {
		return *n
	}
	return 0
}

// Plus is t and u counted together.
func (t Totals) Plus(u Totals) Totals {
	for _, k := range ChangeKinds() {
		*t.count(k) += u.Of(k)
	}
	return t
}

// IsZero reports whether t counts no change.
func (t Totals) IsZero() bool { return t == Totals{} }

// count is t's count of kind k, nil for a kind it doesn't count.
func (t *Totals) count(k ChangeKind) *int {
	switch k {
	case ChangeKindAdd:
		return &t.Add
	case ChangeKindChange:
		return &t.Change
	case ChangeKindReplace:
		return &t.Replace
	case ChangeKindDestroy:
		return &t.Destroy
	case ChangeKindImport:
		return &t.Import
	case ChangeKindMove:
		return &t.Move
	case ChangeKindForget:
		return &t.Forget
	}
	return nil
}

// UnitChanges are a unit's changes: its resources', and the outputs it
// changes, by name. A unit that changes outputs alone still has changes to
// apply, which save the outputs' new values.
type UnitChanges struct {
	Unit    unit.Path `json:"unit"`
	Changes []Change  `json:"changes,omitempty"`
	Outputs []string  `json:"outputs,omitempty"`
}

// Totals count the unit's changes by kind.
func (u UnitChanges) Totals() Totals { return Count(u.Changes) }

// Deletion is a change that deletes a resource, and its unit: a destroy or a
// replacement (7.2.3).
type Deletion struct {
	Unit   unit.Path `json:"unit"`
	Change Change    `json:"change"`
}

// Flag is a flag on a plan (3.4.8, 7.3), with the facts its words come from.
type Flag struct {
	Level   FlagLevel `json:"level"`
	Kind    FlagKind  `json:"kind"`
	Address string    `json:"address,omitempty"`
	// Deposed is the key of the deposed object the flag is about, empty for
	// the resource's current object.
	Deposed string    `json:"deposed,omitempty"`
	Unit    unit.Path `json:"unit,omitzero"`
	// ForcedBy are the attributes that force a replacement.
	ForcedBy []string `json:"forced_by,omitempty"`
	// HoldsData is whether the resource holds data (7.4).
	HoldsData bool `json:"holds_data,omitzero"`
	// Then is what the same apply does to a resource it imports: a
	// replacement or a destroy, empty for a clean import (7.3.2).
	Then ChangeKind `json:"then,omitzero"`
	// From is where a move takes the resource from.
	From string `json:"from,omitempty"`
	// Wait is why a unit waits for the next round.
	Wait *Wait `json:"wait,omitempty"`
	// Mocks are the mock outputs from outside the run a mocked unit's plan
	// read.
	Mocks *Mocks `json:"mocks,omitempty"`
	// Count is how many changes a folded flag stands for, 0 for a flag of
	// one (7.3.6).
	Count int `json:"count,omitzero"`
	// Diagnostic is an error's diagnostic from the tools, verbatim, a line to
	// an entry.
	Diagnostic []string `json:"diagnostic,omitempty"`
}

// SortFlags orders flags most serious first (7.2.1): red, amber, note, then
// errors, which stand apart, keeping the order of each level's flags. A
// level it doesn't know goes last.
func SortFlags(flags []Flag) {
	levels := FlagLevels()
	rank := func(l FlagLevel) int {
		if i := slices.Index(levels, l); i >= 0 {
			return i
		}
		return len(levels)
	}
	slices.SortStableFunc(flags, func(a, b Flag) int { return cmp.Compare(rank(a.Level), rank(b.Level)) })
}

// Wait is why a unit waits for the next round.
type Wait struct {
	Reason WaitReason `json:"reason"`
	// From are the units the reason names: whose mock outputs it was planned
	// against, whose outputs its plan reads and their apply changes, or which
	// wait themselves.
	From []unit.Path `json:"from,omitempty"`
}

// UnitWait is a unit that waits for the next round, and why.
type UnitWait struct {
	Unit unit.Path `json:"unit"`
	Wait
}

// Mocks are the dependencies whose mock outputs a unit's plan read that no
// round of the run can replace with real ones: units of the repo the run
// doesn't take, units of the run mocked themselves, which never apply in
// it, and folders outside the root, as Terragrunt names them. So the plan
// never applies, and the unit never waits for a round.
type Mocks struct {
	Units   []unit.Path `json:"units,omitempty"`
	Folders []string    `json:"folders,omitempty"`
}

// Failure is what a unit's failed apply left (4.6.4): the changes that didn't
// apply, the resources that stand as they were, and the tools' diagnostic,
// verbatim, a line to an entry. A unit whose outcome is unknown may have
// applied what no line says, as may a failed unit whose apply's log was
// read short, so has neither changes not applied nor resources standing
// (decision 56).
type Failure struct {
	NotApplied []Change `json:"not_applied,omitempty"`
	Standing   []string `json:"standing,omitempty"`
	Diagnostic []string `json:"diagnostic,omitempty"`
}

// Result is how a unit's part in a run ended (3.4.10).
type Result struct {
	Unit    unit.Path `json:"unit"`
	Outcome Outcome   `json:"outcome"`
	// Round is the round the unit's part was in, or would have been.
	Round    int           `json:"round"`
	Duration time.Duration `json:"duration,omitzero"`
	// Applied is how many changes applied, of the Planned, as UnitFailed
	// counts them.
	Applied int `json:"applied"`
	Planned int `json:"planned"`
	// Needs is the failed unit that kept a skipped unit from running.
	Needs unit.Path `json:"needs,omitzero"`
	// Unreached is why a unit wasn't reached: how the run ended before its
	// round, or its round's apply, failed, cancelled, rejected or expired
	// (4.6.4, 4.8.4).
	Unreached State `json:"unreached,omitzero"`
	// Why is why a unit reads unknown, where terrace knows: its Terragrunt
	// killed at the end of terrace's grace (4.8.11). Empty where terrace
	// knows nothing more.
	Why UnknownWhy `json:"why,omitzero"`
	// Mocks are what kept a unit not reached from applying in any round:
	// the mock outputs its plan read that are never real in the run, of a
	// unit or folder outside it, or of a unit of it mocked itself. A unit
	// mocked has Mocks set and Unreached empty, however the run ended.
	Mocks *Mocks `json:"mocks,omitempty"`
	// Mismatch is the account guard holding a unit not reached back from
	// its apply (2.5.3).
	Mismatch *AccountMismatch `json:"account_mismatch,omitempty"`
	Failure
}

// AccountMismatch is the account guard refusing a unit's apply: the
// credentials the apply runs with reach another account than the unit's
// guard file names (2.5.3).
type AccountMismatch struct {
	Expected account.ID `json:"expected"`
	Found    account.ID `json:"found"`
	// Profile is the profile the apply runs with, empty where it runs with
	// the environment's own credentials (6.1.3).
	Profile config.ProfileName `json:"profile,omitempty"`
}

// OfferRefused is the refusal an apply of a plan's units would meet, which
// keeps its offer from being taken: its kind, as the refusal's error knows
// it (a tier that never applies, a unit with no account, or profiles that
// differ), and what it names.
type OfferRefused struct {
	Kind errkind.Kind `json:"kind"`
	// Tiers are the tiers that never allow the apply, for a refusal of that
	// kind.
	Tiers []config.TierName `json:"tiers,omitempty"`
	// Units are the units in the way: those in the tiers that never allow
	// it, those with no account, or those whose profiles differ.
	Units []unit.Path `json:"units,omitempty"`
}

// Question is one of a run's questions: the round it asks in, and its place
// among the questions the run has asked, from 1. An answer names the
// question it answers, so one meant for a question since passed lands on no
// other (4.4.8).
type Question struct {
	Round int `json:"round"`
	Seq   int `json:"seq"`
}

// IsZero reports whether q is no question.
func (q Question) IsZero() bool { return q == Question{} }

// Host is the machine a run's process runs on, and the boot it's in, which a
// restart changes. Only the boot decides anything, whether the run's process
// can still be alive; the name and the machine's id are for people to read.
type Host struct {
	Name    string `json:"name"`
	Machine string `json:"machine,omitempty"`
	Boot    string `json:"boot"`
}

// Step is a next step: what it's for, and the command that takes it, with
// the run's own target and flags.
type Step struct {
	Kind    StepKind `json:"kind"`
	Command string   `json:"command"`
}
