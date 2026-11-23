package seam_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func change(kind seam.ChangeKind, address string) seam.Change {
	return seam.Change{Kind: kind, Address: address}
}

func TestCountTotalsChangesByKind(t *testing.T) {
	changes := []seam.Change{
		change(seam.ChangeKindAdd, "aws_sns_topic.oncall"),
		change(seam.ChangeKindAdd, "aws_sns_topic.pager"),
		change(seam.ChangeKindChange, "aws_iam_role.deploy"),
		change(seam.ChangeKindReplace, "aws_db_instance.main"),
		change(seam.ChangeKindDestroy, "aws_lb_listener_rule.legacy_redirect"),
		change(seam.ChangeKindImport, "aws_s3_bucket.logs"),
		change(seam.ChangeKindMove, "aws_iam_role.read_only"),
		change(seam.ChangeKindForget, "aws_s3_bucket.cloudtrail_2019"),
	}

	got := seam.Count(changes)

	want := seam.Totals{Add: 2, Change: 1, Replace: 1, Destroy: 1, Import: 1, Move: 1, Forget: 1}
	if got != want {
		t.Errorf("Count(%v) = %+v, want %+v", changes, got, want)
	}
}

func TestTotalsOfEachKind(t *testing.T) {
	totals := seam.Totals{Add: 1, Change: 2, Replace: 3, Destroy: 4, Import: 5, Move: 6, Forget: 7}
	for i, k := range seam.ChangeKinds() {
		if got := totals.Of(k); got != i+1 {
			t.Errorf("%+v.Of(%s) = %d, want %d", totals, k, got, i+1)
		}
	}
}

func TestTotalsPlusCountsBothTogether(t *testing.T) {
	a := seam.Totals{Add: 1, Replace: 1, Forget: 2}
	b := seam.Totals{Add: 2, Change: 3, Forget: 1}

	got := a.Plus(b)

	if want := (seam.Totals{Add: 3, Change: 3, Replace: 1, Forget: 3}); got != want {
		t.Errorf("%+v.Plus(%+v) = %+v, want %+v", a, b, got, want)
	}
}

func TestTotalsAreZeroOnlyWithNoChange(t *testing.T) {
	if !(seam.Totals{}).IsZero() {
		t.Error("Totals{}.IsZero() = false, want true")
	}
	if (seam.Totals{Forget: 1}).IsZero() {
		t.Error("Totals{Forget: 1}.IsZero() = true, want false")
	}
}

func TestCountCountsAnImportOrAMoveBesideAnotherKind(t *testing.T) {
	tests := []struct {
		name   string
		change seam.Change
		want   seam.Totals
	}{
		{"a clean import", seam.Change{Kind: seam.ChangeKindImport, Imports: true}, seam.Totals{Import: 1}},
		{"an import that updates", seam.Change{Kind: seam.ChangeKindChange, Imports: true}, seam.Totals{Change: 1, Import: 1}},
		{"an import replaced", seam.Change{Kind: seam.ChangeKindReplace, Imports: true}, seam.Totals{Replace: 1, Import: 1}},
		{"a move alone", seam.Change{Kind: seam.ChangeKindMove, From: "a.old"}, seam.Totals{Move: 1}},
		{"a move that changes", seam.Change{Kind: seam.ChangeKindChange, From: "a.old"}, seam.Totals{Change: 1, Move: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := seam.Count([]seam.Change{tt.change}); got != tt.want {
				t.Errorf("Count(%+v) = %+v, want %+v", tt.change, got, tt.want)
			}
		})
	}
}

func TestSortFlagsPutsTheMostSeriousFirstAndErrorsLast(t *testing.T) {
	flags := []seam.Flag{
		{Level: seam.FlagLevelError, Address: "error"},
		{Level: seam.FlagLevelNote, Address: "note 1"},
		{Level: "", Address: "unknown"},
		{Level: seam.FlagLevelAmber, Address: "amber 1"},
		{Level: seam.FlagLevelNote, Address: "note 2"},
		{Level: seam.FlagLevelRed, Address: "red"},
		{Level: seam.FlagLevelAmber, Address: "amber 2"},
	}

	seam.SortFlags(flags)

	var got []string
	for _, f := range flags {
		got = append(got, f.Address)
	}
	want := []string{"red", "amber 1", "amber 2", "note 1", "note 2", "error", "unknown"}
	if !slices.Equal(got, want) {
		t.Errorf("SortFlags() = %q, want %q", got, want)
	}
}

func TestSummaryTotalsEveryUnitsChanges(t *testing.T) {
	s := seam.Summary{Units: []seam.UnitChanges{
		{Unit: path("api/database"), Changes: []seam.Change{change(seam.ChangeKindReplace, "aws_db_instance.main")}},
		{Unit: path("ops/sns"), Changes: []seam.Change{
			change(seam.ChangeKindAdd, "aws_sns_topic.oncall"),
			change(seam.ChangeKindAdd, "aws_sns_topic.pager"),
		}},
	}}

	if got, want := s.Totals(), (seam.Totals{Add: 2, Replace: 1}); got != want {
		t.Errorf("Summary.Totals() = %+v, want %+v", got, want)
	}
}

func TestSummaryDeletionsListReplacementsFirstThenDestroys(t *testing.T) {
	s := seam.Summary{Units: []seam.UnitChanges{
		{Unit: path("api/database"), Changes: []seam.Change{
			change(seam.ChangeKindDestroy, "aws_db_parameter_group.old"),
			change(seam.ChangeKindReplace, "aws_db_instance.main"),
			change(seam.ChangeKindAdd, "aws_db_parameter_group.new"),
		}},
		{Unit: path("ops/sns"), Changes: []seam.Change{
			change(seam.ChangeKindReplace, "aws_sns_topic.oncall"),
			change(seam.ChangeKindForget, "aws_s3_bucket.cloudtrail_2019"),
		}},
	}}

	got := s.Deletions()

	want := []seam.Deletion{
		{Unit: path("api/database"), Change: change(seam.ChangeKindReplace, "aws_db_instance.main")},
		{Unit: path("ops/sns"), Change: change(seam.ChangeKindReplace, "aws_sns_topic.oncall")},
		{Unit: path("api/database"), Change: change(seam.ChangeKindDestroy, "aws_db_parameter_group.old")},
	}
	if !slices.EqualFunc(got, want, func(a, b seam.Deletion) bool {
		return a.Unit == b.Unit && a.Change.Kind == b.Change.Kind && a.Change.Address == b.Change.Address
	}) {
		t.Errorf("Summary.Deletions() = %v, want %v", got, want)
	}
}

// A summary narrowed to the units its round applies counts and lists what
// they change alone: a unit waiting for the next round is in its Units, and
// out of what it applies.
func TestSummaryApplyingIsTheUnitsItsRoundApplies(t *testing.T) {
	s := seam.Summary{
		Units: []seam.UnitChanges{
			{Unit: path("api/database"), Changes: []seam.Change{change(seam.ChangeKindReplace, "aws_db_instance.main")}},
			{Unit: path("data/etl"), Changes: []seam.Change{change(seam.ChangeKindDestroy, "aws_glue_job.old")}},
			{Unit: path("ops/sns"), Changes: []seam.Change{change(seam.ChangeKindAdd, "aws_sns_topic.oncall")}},
		},
		Applies: []unit.Path{path("api/database"), path("ops/sns")},
	}

	applying := s.Applying()

	if got := len(applying.Units); got != 2 || applying.Units[0].Unit != path("api/database") || applying.Units[1].Unit != path("ops/sns") {
		t.Errorf("Summary.Applying().Units = %v, want api/database and ops/sns", applying.Units)
	}
	if got, want := applying.Totals(), (seam.Totals{Add: 1, Replace: 1}); got != want {
		t.Errorf("Summary.Applying().Totals() = %+v, want %+v", got, want)
	}
	if got := applying.Deletions(); len(got) != 1 || got[0].Change.Address != "aws_db_instance.main" {
		t.Errorf("Summary.Applying().Deletions() = %v, want the replacement alone", got)
	}
	if len(s.Units) != 3 {
		t.Errorf("Applying changed the summary's own Units: %v", s.Units)
	}
}

// A summary from a record written before summaries named the units their
// round applies names none: its round applies every unit of its Units.
func TestAnOldSummaryAppliesEveryUnitItChanges(t *testing.T) {
	s := seam.Summary{Units: []seam.UnitChanges{
		{Unit: path("api/database"), Changes: []seam.Change{change(seam.ChangeKindReplace, "aws_db_instance.main")}},
		{Unit: path("data/etl"), Changes: []seam.Change{change(seam.ChangeKindDestroy, "aws_glue_job.old")}},
	}}

	if got, want := s.ApplyUnits(), []unit.Path{path("api/database"), path("data/etl")}; !slices.Equal(got, want) {
		t.Errorf("Summary.ApplyUnits() = %v, want %v", got, want)
	}
	if got := s.Applying().Units; len(got) != 2 {
		t.Errorf("Summary.Applying().Units = %v, want both units", got)
	}
}

func TestChangeForcedByNamesTheAttributesThatForceReplacement(t *testing.T) {
	c := replaceDatabase()
	if got, want := c.ForcedBy(), []string{"engine_version"}; !slices.Equal(got, want) {
		t.Errorf("ForcedBy() = %v, want %v", got, want)
	}
}

func TestOnlyReplacementsAndDestroysDelete(t *testing.T) {
	for _, k := range seam.ChangeKinds() {
		want := k == seam.ChangeKindReplace || k == seam.ChangeKindDestroy
		if got := k.Deletes(); got != want {
			t.Errorf("%s.Deletes() = %v, want %v", k, got, want)
		}
	}
}

// A verb the tier doesn't know needs the unknown level, which config ranks
// strictest.
func TestTierLevelsForEachVerb(t *testing.T) {
	levels := seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever}
	tests := []struct {
		verb config.Verb
		want config.Level
	}{
		{config.VerbPlan, config.LevelAllow},
		{config.VerbApply, config.LevelHuman},
		{config.VerbDestroy, config.LevelNever},
		{"deploy", ""},
	}
	for _, tt := range tests {
		t.Run(string(tt.verb), func(t *testing.T) {
			if got := levels.For(tt.verb); got != tt.want {
				t.Errorf("%+v.For(%s) = %s, want %s", levels, tt.verb, got, tt.want)
			}
		})
	}
}

func TestStatesReadAsTheirPartOfARun(t *testing.T) {
	tests := []struct {
		state                   seam.State
		ended, asking, changing bool
	}{
		{seam.StatePlanning, false, false, false},
		{seam.StatePlanned, false, true, false},
		{seam.StateWaiting, false, true, false},
		{seam.StateSigningIn, false, true, false},
		{seam.StateApplying, false, false, true},
		{seam.StateDestroying, false, false, true},
		{seam.StateCancelling, false, false, false},
		{seam.StateDone, true, false, false},
		{seam.StateFailed, true, false, false},
		{seam.StateCancelled, true, false, false},
		{seam.StateRejected, true, false, false},
		{seam.StateExpired, true, false, false},
		{"", false, false, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			if got := tt.state.Ended(); got != tt.ended {
				t.Errorf("%q.Ended() = %v, want %v", tt.state, got, tt.ended)
			}
			if got := tt.state.Asking(); got != tt.asking {
				t.Errorf("%q.Asking() = %v, want %v", tt.state, got, tt.asking)
			}
			if got := tt.state.Changing(); got != tt.changing {
				t.Errorf("%q.Changing() = %v, want %v", tt.state, got, tt.changing)
			}
		})
	}
}

// member is a member of one of the seam's vocabularies.
type member interface {
	~string
	MarshalText() ([]byte, error)
}

// decoder decodes a member of E.
type decoder[E member] interface {
	*E
	UnmarshalText(b []byte) error
}

// vocabulary checks that every member of a vocabulary decodes as itself and
// encodes as itself, and that the decoder and the encoder refuse the empty
// string and one they don't know.
func vocabulary[E member, P decoder[E]](t *testing.T, members []E) {
	t.Helper()
	for _, m := range members {
		var got E
		if err := P(&got).UnmarshalText([]byte(m)); err != nil || got != m {
			t.Errorf("UnmarshalText(%q) = %q, %v, want %q", m, got, err, m)
		}
		if got, err := m.MarshalText(); err != nil || string(got) != string(m) {
			t.Errorf("%q.MarshalText() = %q, %v, want %q", m, got, err, m)
		}
	}
	for _, s := range []string{"", "bogus"} {
		var got E
		if err := P(&got).UnmarshalText([]byte(s)); !errors.Is(err, seam.ErrUnknownValue) {
			t.Errorf("UnmarshalText(%q) error = %v, want ErrUnknownValue", s, err)
		}
		if _, err := E(s).MarshalText(); !errors.Is(err, seam.ErrUnknownValue) {
			t.Errorf("%q.MarshalText() error = %v, want ErrUnknownValue", s, err)
		}
	}
}

func TestVocabulariesReadEveryMemberAndRefuseTheRest(t *testing.T) {
	t.Run("Type", func(t *testing.T) { vocabulary(t, seam.Types()) })
	t.Run("State", func(t *testing.T) { vocabulary(t, seam.States()) })
	t.Run("Phase", func(t *testing.T) { vocabulary(t, seam.Phases()) })
	t.Run("Need", func(t *testing.T) { vocabulary(t, seam.Needs()) })
	t.Run("By", func(t *testing.T) { vocabulary(t, seam.Bys()) })
	t.Run("Via", func(t *testing.T) { vocabulary(t, seam.Vias()) })
	t.Run("Answer", func(t *testing.T) { vocabulary(t, seam.Answers()) })
	t.Run("ChangeKind", func(t *testing.T) { vocabulary(t, seam.ChangeKinds()) })
	t.Run("AttributeWhy", func(t *testing.T) { vocabulary(t, seam.AttributeWhys()) })
	t.Run("FlagLevel", func(t *testing.T) { vocabulary(t, seam.FlagLevels()) })
	t.Run("FlagKind", func(t *testing.T) { vocabulary(t, seam.FlagKinds()) })
	t.Run("WaitReason", func(t *testing.T) { vocabulary(t, seam.WaitReasons()) })
	t.Run("Outcome", func(t *testing.T) { vocabulary(t, seam.Outcomes()) })
	t.Run("UnknownWhy", func(t *testing.T) { vocabulary(t, seam.UnknownWhys()) })
	t.Run("StepKind", func(t *testing.T) { vocabulary(t, seam.StepKinds()) })
}
