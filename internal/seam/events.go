package seam

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// RunStarted is a run's start. Who started it is By, and when is its entry's
// time.
type RunStarted struct {
	Code   Code        `json:"code"`
	Verb   config.Verb `json:"verb"`
	Target unit.Path   `json:"target"`
	Flags  Flags       `json:"flags"`
	By     By          `json:"by"`
	// Tier is the strictest tier across the run's units, and Levels what
	// each verb needs there.
	Tier   config.TierName `json:"tier"`
	Levels TierLevels      `json:"levels"`
	// Units are in run order.
	Units []Unit `json:"units"`
	// Region is the segment every unit's path shares, which views name once
	// in the header; empty where there's none.
	Region string `json:"region,omitempty"`
	// Count is how many units the run plans or applies.
	Count int `json:"count"`
	// OfferRefused is why a plan's offer can't be taken, nil where it can,
	// and for an apply or a destroy: the apply of the same units that its
	// tiers would refuse (4.7.3).
	OfferRefused *OfferRefused `json:"offer_refused,omitempty"`
	// Host is the machine the run's process runs on, which the record fills
	// in: only there can its liveness be told (4.6.6).
	Host Host `json:"host"`
}

// UnitStarted is a unit starting to plan or apply, or starting over as
// Terragrunt retries it: what the tools said of it before is of an attempt
// that's over, and its step's clock counts from the new one.
type UnitStarted struct {
	Unit  unit.Path `json:"unit"`
	Phase Phase     `json:"phase"`
	Round int       `json:"round"`
}

// UnitOutput is one line of the tools' own output for a unit. The run's log
// keeps the bytes as written (10.2.4); a line here that isn't valid UTF-8 has
// its stray bytes replaced.
type UnitOutput struct {
	Unit unit.Path `json:"unit"`
	Line string    `json:"line"`
}

// UnitPlanned is a unit's plan, saved. A unit's plan, apply, failure, skip
// or exclusion is its word of a round, and it may have a later word in the
// same round, which replaces the earlier one: its word as OpenTofu says
// it's done comes first, and Terragrunt's report at the round's end
// outranks it where it says otherwise, as a hook that failed after.
type UnitPlanned struct {
	Unit    unit.Path `json:"unit"`
	Round   int       `json:"round"`
	Changes []Change  `json:"changes,omitempty"`
	// Outputs are the names of the outputs the plan changes: a plan that
	// changes outputs alone still has changes to apply.
	Outputs  []string      `json:"outputs,omitempty"`
	Duration time.Duration `json:"duration"`
	// Wait is why the unit waits for the next round, nil where it doesn't:
	// planned against mock outputs, and from which units.
	Wait *Wait `json:"wait,omitempty"`
	// Mocks are the mock outputs from outside the run the plan read, nil
	// where it read none: such a plan never applies.
	Mocks *Mocks `json:"mocks,omitempty"`
}

// Unchanged reports whether the plan changes nothing, an output included,
// and neither waits nor read mock outputs.
func (p UnitPlanned) Unchanged() bool {
	return len(p.Changes) == 0 && len(p.Outputs) == 0 && p.Wait == nil && p.Mocks == nil
}

// UnitApplied is a unit's apply, done, a word of its round that a later
// one may replace, as UnitPlanned says.
type UnitApplied struct {
	Unit     unit.Path     `json:"unit"`
	Round    int           `json:"round"`
	Changes  []Change      `json:"changes,omitempty"`
	Duration time.Duration `json:"duration"`
}

// UnitFailed is a unit that failed to plan or apply, a word of its round
// that replaces an earlier one, as UnitPlanned says.
type UnitFailed struct {
	Unit  unit.Path `json:"unit"`
	Phase Phase     `json:"phase"`
	Round int       `json:"round"`
	// Applied is how many changes applied, of the Planned, as OpenTofu's own
	// lines of each resource it finished say, and NotApplied the changes
	// they say didn't. Those the lines can't say either way, as a move's,
	// are neither: Applied and NotApplied may count fewer than Planned.
	Applied  int           `json:"applied"`
	Planned  int           `json:"planned"`
	Duration time.Duration `json:"duration"`
	Failure
}

// UnitSkipped is a unit that didn't run because a unit it needs failed, a
// word of its round, as UnitPlanned says.
type UnitSkipped struct {
	Unit  unit.Path `json:"unit"`
	Round int       `json:"round"`
	Needs unit.Path `json:"needs"`
	// Duration is how long Terragrunt took over it, as its report says.
	Duration time.Duration `json:"duration,omitzero"`
}

// UnitExcluded is a unit the run leaves out, and why, in Terragrunt's words:
// a word of its round that replaces an earlier one, as UnitPlanned says, as
// of a unit whose error its errors block ignored.
type UnitExcluded struct {
	Unit   unit.Path `json:"unit"`
	Reason string    `json:"reason"`
}

// Progress is how far a round's plan or apply has got, of the Total units
// it runs: Done are those with a word of the round, Running those started
// with none yet, and Queued those not yet started, NoChanges counting the
// done that changed nothing. Each unit's latest word counts, so a later
// Progress may count fewer done or unchanged. The last of a round comes
// once Terragrunt's report has had its word, running none: a unit the
// report has no word of, as one it didn't run or can't say how it ended,
// and that had none as it finished, is still queued, in a plan or an apply
// alike.
type Progress struct {
	Phase     Phase `json:"phase"`
	Round     int   `json:"round"`
	Done      int   `json:"done"`
	Total     int   `json:"total"`
	Running   int   `json:"running"`
	Queued    int   `json:"queued"`
	NoChanges int   `json:"no_changes"`
	// Estimate is how long the round's plan or apply has left, as the
	// engine reckons it as of the entry's time, unrounded; zero where it
	// can't tell.
	Estimate time.Duration `json:"estimate,omitzero"`
}

// Summary is a round's plan, summed up (7.2): a later round's covers that
// round alone.
type Summary struct {
	Round     int       `json:"round"`
	Rounds    int       `json:"rounds"`
	PlannedAt time.Time `json:"planned_at"`
	// ExpiresAt is zero for a plan with no changes.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// Needs is what the plan needs, from its tier and what it deletes. The
	// question may ask less: ApprovalWaiting says what it asks.
	Needs     Need           `json:"needs"`
	Flags     []Flag         `json:"flags,omitempty"`
	Units     []UnitChanges  `json:"units,omitempty"`
	Unchanged []unit.Path    `json:"unchanged,omitempty"`
	Excluded  []UnitExcluded `json:"excluded,omitempty"`
	// NotPlanned are the round's units that have no plan: those that
	// failed to plan, whose error flags say why, and those Terragrunt
	// didn't run, each needing the unit whose failure stopped it where
	// Terragrunt names one (4.6.4). Each unit of the round is in Units,
	// Unchanged, Excluded or NotPlanned.
	NotPlanned []UnitNotPlanned `json:"not_planned,omitempty"`
	// Applies are the units of Units the round applies, in run order: not
	// those that wait for a later round, nor those planned against mock
	// outputs from outside the run.
	Applies []unit.Path `json:"applies,omitempty"`
}

// UnitNotPlanned is a unit a round's plan has no plan of, and the unit
// whose failure kept it from planning, where Terragrunt names one.
type UnitNotPlanned struct {
	Unit  unit.Path `json:"unit"`
	Needs unit.Path `json:"needs,omitzero"`
}

// ApplyUnits are the units s's round applies: its Applies, or, in a record
// written before summaries named them, every unit of its Units. A round
// that applies nothing asks nothing, so no question reads it as all.
func (s Summary) ApplyUnits() []unit.Path {
	if len(s.Applies) > 0 {
		return s.Applies
	}
	out := make([]unit.Path, len(s.Units))
	for i, u := range s.Units {
		out[i] = u.Unit
	}
	return out
}

// Applying is s of the units its round applies alone: its Units narrowed
// to its ApplyUnits.
func (s Summary) Applying() Summary {
	applies := s.ApplyUnits()
	s.Units = slices.DeleteFunc(slices.Clone(s.Units), func(u UnitChanges) bool { return !slices.Contains(applies, u.Unit) })
	return s
}

// Totals count the round's changes by kind.
func (s Summary) Totals() Totals {
	var t Totals
	for _, u := range s.Units {
		t = t.Plus(u.Totals())
	}
	return t
}

// Deletions are the changes that delete a resource: replacements first, then
// destroys, each in the order of the units.
func (s Summary) Deletions() []Deletion {
	var out []Deletion
	for _, kind := range []ChangeKind{ChangeKindReplace, ChangeKindDestroy} {
		for _, u := range s.Units {
			for _, c := range u.Changes {
				if c.Kind == kind {
					out = append(out, Deletion{Unit: u.Unit, Change: c})
				}
			}
		}
	}
	return out
}

// NoteAttached is the agent's note on a run (9.3). A later note never
// replaces an earlier one.
type NoteAttached struct {
	Text string `json:"text"`
}

// ApprovalWaiting is a run's question put: the click for an apply or
// destroy, or the offer of a plan (4.7).
type ApprovalWaiting struct {
	Round int `json:"round"`
	// Needs is what this question asks for: what its plan's Summary needs,
	// the delete sign-in each time a round deletes where the tier names one
	// (4.5.8).
	Needs     Need      `json:"needs"`
	ExpiresAt time.Time `json:"expires_at"`
	// SignInMissing is whether the question asks for the delete sign-in the
	// run's tier names, and the AWS config didn't make it one as the run
	// started. Nothing can approve such a question; it waits until it's
	// rejected, cancelled or expired (5.1.6). A record from before 0.4.0
	// carries it also where the tier named none.
	SignInMissing bool `json:"signin_missing,omitzero"`
	// SignIn is the delete sign-in's profile, which a view in the person's
	// terminal signs in to, where the question asks for the sign-in.
	SignIn config.ProfileName `json:"signin,omitzero"`
}

// ApplyStarted is a round's apply begun. The run's process records it as
// the apply begins: at once where the round's plan needs nothing, and in a
// round that asks, once its click lands, or its sign-in where it needs one,
// or once a held click is let go, its login fixed. A round approved applies
// nothing before it.
type ApplyStarted struct {
	Round int `json:"round"`
}

// Answered is a run's question answered: which question, and how. An
// expiry has no By or Via, and every other answer has both.
type Answered struct {
	Question Question `json:"question"`
	Answer   Answer   `json:"answer"`
	By       By       `json:"by,omitzero"`
	Via      Via      `json:"via,omitzero"`
}

// ErrNoAnswerer is returned, wrapped, for an answer with no By or Via that
// isn't an expiry, or an expiry with one.
var ErrNoAnswerer = errors.New("an answer is by someone, from somewhere, and an expiry by no one")

func (a Answered) check() error {
	if (a.Answer == AnswerExpired) != (a.By == "" && a.Via == "") || (a.By == "") != (a.Via == "") {
		return fmt.Errorf("%s by %q via %q: %w", a.Answer, a.By, a.Via, ErrNoAnswerer)
	}
	return nil
}

// ClickHeld is a click that landed on Question but can't be acted on yet:
// checked just before the apply, after the delete sign-in where the round
// needs one, the apply profile's login has expired, so the run's process
// holds the click, and the run waits again, until the login is fixed and
// its apply starts, or its plan expires (4.4.7).
type ClickHeld struct {
	Question Question `json:"question"`
	// Profile is the apply profile whose login expired, which the login
	// command is built from: never a command, as the record is one the agent
	// can write (5.5.8). A view checks it against the run's tier.
	Profile config.ProfileName `json:"profile"`
}

// ErrNothingHeld is returned, wrapped, for a ClickHeld that names no question
// or no profile.
var ErrNothingHeld = errors.New("a held click names its question and the apply profile")

func (h ClickHeld) check() error {
	if h.Question.IsZero() || h.Profile == "" {
		return fmt.Errorf("click held on %+v for profile %q: %w", h.Question, h.Profile, ErrNothingHeld)
	}
	return nil
}

// CancelRequested is a cancel landed on a run (4.8): a run that waits ends at
// once, and one that's running lets its running units finish.
type CancelRequested struct {
	By  By  `json:"by"`
	Via Via `json:"via"`
}

// SignInStarted is a delete sign-in under way in a person's terminal. Its
// link and code never enter the record: the view that shows them starts the
// sign-in itself (5.5.8).
type SignInStarted struct {
	// User is the delete sign-in's user.
	User          string     `json:"user"`
	Deletes       []Deletion `json:"deletes"`
	CodeExpiresAt time.Time  `json:"code_expires_at"`
}

// SignedIn is the delete sign-in done.
type SignedIn struct {
	User string `json:"user"`
}

// RoundFinished is a round's apply done.
type RoundFinished struct {
	Round    int           `json:"round"`
	Applied  []unit.Path   `json:"applied,omitempty"`
	Totals   Totals        `json:"totals"`
	Duration time.Duration `json:"duration"`
	// Waiting are the units that wait for the next round.
	Waiting []UnitWait `json:"waiting,omitempty"`
}

// RunFinished is a run's close (4.9). The run's process writes it; where
// the process stopped without closing the run, the record writes it as the
// next terrace command reads the run (4.6.6). A run that was live then ends
// failed, its units as its events tell them, each unit of a round whose
// apply began but never finished that they don't settle unknown (4.8.11);
// one an answer, an expiry or a cancel had ended as it asked ends as it
// did, its duration to then, with its end's next steps alone: no results,
// totals, unchanged or excluded units.
type RunFinished struct {
	// End is how it ended: done, failed, cancelled, rejected or expired.
	End State `json:"end"`
	// Round is the round it ended in, of its Rounds.
	Round    int           `json:"round"`
	Rounds   int           `json:"rounds"`
	Duration time.Duration `json:"duration"`
	// Results are each unit's outcome once the run has applied (3.4.10):
	// every unit of a run that applied, an apply, a destroy or a plan whose
	// offer was taken, is in Results, Unchanged or Excluded. A plan that
	// applied nothing has none: its summary says what each unit planned.
	Results []Result `json:"results,omitempty"`
	// Totals count what applied.
	Totals    Totals      `json:"totals"`
	Unchanged []unit.Path `json:"unchanged,omitempty"`
	// Excluded are the units Terragrunt left out of the run, its plan or its
	// apply, with its reason.
	Excluded []UnitExcluded `json:"excluded,omitempty"`
	// StoppedWhile is set on a failed close where the run's process stopped
	// before the run came to its end: what the run was doing then (4.6.6).
	// The record takes no other close that carries it, as a cancelled one,
	// the cancel having won.
	StoppedWhile State  `json:"stopped_while,omitzero"`
	Next         []Step `json:"next,omitempty"`
}

// Type is TypeRunStarted.
func (RunStarted) Type() Type { return TypeRunStarted }

// Type is TypeUnitStarted.
func (UnitStarted) Type() Type { return TypeUnitStarted }

// Type is TypeUnitOutput.
func (UnitOutput) Type() Type { return TypeUnitOutput }

// Type is TypeUnitPlanned.
func (UnitPlanned) Type() Type { return TypeUnitPlanned }

// Type is TypeUnitApplied.
func (UnitApplied) Type() Type { return TypeUnitApplied }

// Type is TypeUnitFailed.
func (UnitFailed) Type() Type { return TypeUnitFailed }

// Type is TypeUnitSkipped.
func (UnitSkipped) Type() Type { return TypeUnitSkipped }

// Type is TypeUnitExcluded.
func (UnitExcluded) Type() Type { return TypeUnitExcluded }

// Type is TypeProgress.
func (Progress) Type() Type { return TypeProgress }

// Type is TypeSummary.
func (Summary) Type() Type { return TypeSummary }

// Type is TypeNoteAttached.
func (NoteAttached) Type() Type { return TypeNoteAttached }

// Type is TypeApprovalWaiting.
func (ApprovalWaiting) Type() Type { return TypeApprovalWaiting }

// Type is TypeApplyStarted.
func (ApplyStarted) Type() Type { return TypeApplyStarted }

// Type is TypeAnswered.
func (Answered) Type() Type { return TypeAnswered }

// Type is TypeClickHeld.
func (ClickHeld) Type() Type { return TypeClickHeld }

// Type is TypeCancelRequested.
func (CancelRequested) Type() Type { return TypeCancelRequested }

// Type is TypeSignInStarted.
func (SignInStarted) Type() Type { return TypeSignInStarted }

// Type is TypeSignedIn.
func (SignedIn) Type() Type { return TypeSignedIn }

// Type is TypeRoundFinished.
func (RoundFinished) Type() Type { return TypeRoundFinished }

// Type is TypeRunFinished.
func (RunFinished) Type() Type { return TypeRunFinished }
