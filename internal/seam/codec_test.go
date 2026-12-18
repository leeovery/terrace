package seam_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"flag"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

var update = flag.Bool("update", false, "write testdata/entries.jsonl from what the tests encode")

var planned = time.Date(2026, 11, 17, 14, 2, 0, 0, time.UTC)

func at(minutes int) time.Time { return planned.Add(time.Duration(minutes) * time.Minute) }

func replaceDatabase() seam.Change {
	return seam.Change{
		Kind:    seam.ChangeKindReplace,
		Address: "aws_db_instance.main",
		Why:     "replace_because_cannot_update",
		Attributes: []seam.Attribute{
			{
				Name:   "engine_version",
				Before: jsontext.Value(`"15.4"`),
				After:  jsontext.Value(`"16.1"`),
				Why:    seam.AttributeWhyForcesReplacement,
			},
			{Name: "password", Sensitive: true},
			{Name: "endpoint", Before: jsontext.Value(`"db.acme.internal"`), KnownAfterApply: true},
		},
	}
}

func moveRole() seam.Change {
	return seam.Change{
		Kind:    seam.ChangeKindMove,
		Address: "aws_iam_role.read_only",
		From:    "aws_iam_role.readonly",
	}
}

// sampleEntries are one entry of every event type, with every field set, so a
// field whose stored form changes or goes missing shows in the golden file.
func sampleEntries() []seam.Entry {
	failure := seam.Failure{
		NotApplied: []seam.Change{replaceDatabase()},
		Standing:   []string{"aws_db_instance.main"},
		Diagnostic: []string{"╷", "│ Error: creating RDS DB Instance: InvalidParameterCombination", "╵"},
	}
	deletes := []seam.Deletion{{Unit: path("acme-prod/production/api/database"), Change: replaceDatabase()}}
	waits := seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{path("acme-prod/production/data/stream")}}
	mocks := func() *seam.Mocks {
		return &seam.Mocks{Units: []unit.Path{path("acme-prod/production/data/stream")}, Folders: []string{"/home/acme/shared/vpc"}}
	}
	return []seam.Entry{
		{Time: at(0), Event: seam.RunStarted{
			Code:   "k7f2",
			Verb:   config.VerbApply,
			Target: path("acme-prod/production"),
			Flags:  seam.Flags{WithDeps: true, Local: true, Affected: true},
			By:     seam.ByAgent,
			Tier:   "production",
			Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
			Units: []seam.Unit{
				{Path: path("acme-prod/production/eu-west-1/api/database"), Name: "api/database"},
				{Path: path("acme-prod/production/eu-west-1/data/etl"), Name: "data/etl"},
			},
			Region: "eu-west-1",
			Count:  2,
			OfferRefused: &seam.OfferRefused{
				Kind:  errkind.KindNever,
				Tiers: []config.TierName{"legacy"},
				Units: []unit.Path{path("acme-prod/production/eu-west-1/data/etl")},
			},
			Host: seam.Host{
				Name: "build-01", Machine: "3f1e2d4c-5b6a-4798-8a9b-0c1d2e3f4a5b", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c",
			},
		}},
		{Time: at(1), Event: seam.UnitStarted{Unit: path("acme-prod/production/api/database"), Phase: seam.PhasePlan, Round: 1}},
		{Time: at(1), Event: seam.UnitOutput{Unit: path("acme-prod/production/api/database"), Line: "aws_db_instance.main: Refreshing state... [id=acme-prod-main]"}},
		{Time: at(2), Event: seam.UnitPlanned{
			Unit:     path("acme-prod/production/api/database"),
			Round:    1,
			Changes:  []seam.Change{replaceDatabase(), moveRole()},
			Outputs:  []string{"endpoint"},
			Duration: 4100 * time.Millisecond,
			Wait:     &waits,
			Mocks:    mocks(),
		}},
		{Time: at(3), Event: seam.UnitApplied{
			Unit:     path("acme-prod/production/api/database"),
			Round:    1,
			Changes:  []seam.Change{moveRole()},
			Duration: 82 * time.Second,
		}},
		{Time: at(4), Event: seam.UnitFailed{
			Unit:     path("acme-prod/production/api/database"),
			Phase:    seam.PhaseApply,
			Round:    1,
			Applied:  3,
			Planned:  4,
			Duration: 65 * time.Second,
			Failure:  failure,
		}},
		{Time: at(4), Event: seam.UnitSkipped{
			Unit: path("acme-prod/production/api/service"), Round: 1, Needs: path("acme-prod/production/api/database"), Duration: time.Second,
		}},
		{Time: at(0), Event: seam.UnitExcluded{Unit: path("acme-prod/production/network/transit"), Reason: "exclude block"}},
		{Time: at(1), Event: seam.Progress{
			Phase: seam.PhasePlan, Round: 1, Done: 31, Total: 40, Running: 3, Queued: 6, NoChanges: 15,
		}},
		{Time: at(2), Event: seam.Summary{
			Round:     1,
			Rounds:    2,
			PlannedAt: planned,
			ExpiresAt: at(60),
			Needs:     seam.NeedClickAndSignin,
			Flags: []seam.Flag{
				{
					Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main",
					Unit: path("acme-prod/production/api/database"), ForcedBy: []string{"engine_version"}, HoldsData: true,
				},
				{
					Level: seam.FlagLevelRed, Kind: seam.FlagKindImport, Address: "aws_s3_bucket.logs",
					Unit: path("acme-prod/production/ops/logs"), Then: seam.ChangeKindDestroy,
				},
				{
					Level: seam.FlagLevelNote, Kind: seam.FlagKindMove, Address: "aws_iam_role.read_only",
					Unit: path("acme-prod/production/iam"), From: "aws_iam_role.readonly",
				},
				{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: path("acme-prod/production/data/etl"), Wait: &waits},
				{Level: seam.FlagLevelNote, Kind: seam.FlagKindMocked, Unit: path("acme-prod/production/data/etl"), Mocks: mocks()},
				{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: 212},
				{
					Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: path("acme-prod/production/ops/alarms"),
					Diagnostic: []string{"Error: Unsupported argument"},
				},
				{
					Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: "aws_db_instance.main", Deposed: "abcd1234",
					Unit: path("acme-prod/production/api/database"), HoldsData: true,
				},
			},
			Units: []seam.UnitChanges{
				{
					Unit: path("acme-prod/production/api/database"),
					Changes: []seam.Change{
						replaceDatabase(),
						{Kind: seam.ChangeKindDestroy, Address: "aws_db_instance.main", Deposed: "abcd1234"},
						{Kind: seam.ChangeKindChange, Address: "aws_s3_bucket.logs", Imports: true},
					},
					Outputs: []string{"endpoint"},
				},
				{Unit: path("acme-prod/production/data/stream"), Outputs: []string{"stream_arn"}},
			},
			Unchanged: []unit.Path{path("acme-prod/production/api/cache")},
			Excluded:  []seam.UnitExcluded{{Unit: path("acme-prod/production/network/transit"), Reason: "exclude block"}},
			NotPlanned: []seam.UnitNotPlanned{
				{Unit: path("acme-prod/production/ops/alarms")},
				{Unit: path("acme-prod/production/ops/dashboards"), Needs: path("acme-prod/production/ops/alarms")},
			},
		}},
		{Time: at(3), Event: seam.NoteAttached{Text: "The upgrade is why this replaces the database."}},
		{Time: at(2), Event: seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: at(60), SignIn: "acme-prod-delete"}},
		{Time: at(7), Event: seam.ApplyStarted{Round: 2}},
		{Time: at(8), Event: seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaApprove,
		}},
		{Time: at(8), Event: seam.ClickHeld{
			Question: seam.Question{Round: 1, Seq: 1}, Profile: "acme-prod",
		}},
		{Time: at(15), Event: seam.CancelRequested{By: seam.ByAgent, Via: seam.ViaTerminal}},
		{Time: at(8), Event: seam.SignInStarted{User: "acme-prod-delete", Deletes: deletes, CodeExpiresAt: at(18)}},
		{Time: at(9), Event: seam.SignedIn{User: "acme-prod-delete"}},
		{Time: at(12), Event: seam.RoundFinished{
			Round:    1,
			Applied:  []unit.Path{path("acme-prod/production/api/database")},
			Totals:   seam.Totals{Add: 15, Change: 20, Replace: 1, Destroy: 2, Import: 1, Move: 1, Forget: 1},
			Duration: 4 * time.Minute,
			Waiting:  []seam.UnitWait{{Unit: path("acme-prod/production/data/etl"), Wait: waits}},
		}},
		{Time: at(20), Event: seam.RunFinished{
			End:      seam.StateFailed,
			Round:    1,
			Rounds:   2,
			Duration: 18 * time.Minute,
			Results: []seam.Result{
				{
					Unit: path("acme-prod/production/api/database"), Outcome: seam.OutcomeFailed, Round: 1,
					Duration: 65 * time.Second, Applied: 3, Planned: 4, Needs: path("acme-prod/production/platform/vpc"),
					Unreached: seam.StateCancelled, Why: seam.UnknownWhyKilled, Mocks: mocks(), Failure: failure,
					Mismatch: &seam.AccountMismatch{Expected: "111122223333", Found: "444455556666", Profile: "acme-prod"},
				},
			},
			Totals:       seam.Totals{Add: 15, Change: 20, Replace: 1, Destroy: 2, Import: 1, Move: 1, Forget: 1},
			Unchanged:    []unit.Path{path("acme-prod/production/api/cache")},
			Excluded:     []seam.UnitExcluded{{Unit: path("acme-prod/production/api/service"), Reason: "exclude_block"}},
			StoppedWhile: seam.StateApplying,
			Next:         []seam.Step{{Kind: seam.StepKindLog, Command: "terrace show k7f2 --log"}},
		}},
	}
}

func TestSampleEntriesCoverEveryEventType(t *testing.T) {
	var got []seam.Type
	for _, e := range sampleEntries() {
		got = append(got, e.Event.Type())
	}
	slices.Sort(got)
	want := seam.Types()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("sample entries' types = %v, want one of each: %v", got, want)
	}
}

func TestEntriesKeepTheirStoredForm(t *testing.T) {
	var got bytes.Buffer
	for _, e := range sampleEntries() {
		b, _, err := seam.EncodeEntry(e)
		if err != nil {
			t.Fatalf("EncodeEntry(%s) error = %v", e.Event.Type(), err)
		}
		got.Write(b)
		got.WriteByte('\n')
	}
	golden := filepath.Join("testdata", "entries.jsonl")
	if *update {
		if err := os.WriteFile(golden, got.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	gotLines, wantLines := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
	for i := range max(len(gotLines), len(wantLines)) {
		g, w := lineAt(gotLines, i), lineAt(wantLines, i)
		if g != w {
			t.Errorf("line %d of the events file:\n got %s\nwant %s", i+1, g, w)
		}
	}
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}
	return "(none)"
}

func TestEntriesReadBackAsWritten(t *testing.T) {
	for _, want := range sampleEntries() {
		t.Run(string(want.Event.Type()), func(t *testing.T) {
			b, _, err := seam.EncodeEntry(want)
			if err != nil {
				t.Fatalf("EncodeEntry() error = %v", err)
			}
			got, err := seam.UnmarshalEntry(b)
			if err != nil {
				t.Fatalf("UnmarshalEntry(%s) error = %v", b, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("UnmarshalEntry(EncodeEntry(e)) = %+v, want %+v", got, want)
			}
		})
	}
}

func TestEntriesAreStoredInUTC(t *testing.T) {
	local := time.Date(2026, 11, 17, 15, 2, 0, 0, time.FixedZone("CET", 3600))
	b, _, err := seam.EncodeEntry(seam.Entry{Time: local, Event: seam.SignedIn{User: "acme-prod-delete"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"time":"2026-11-17T14:02:00Z"`; !strings.Contains(string(b), want) {
		t.Errorf("EncodeEntry() = %s, want it to hold %s", b, want)
	}
}

func TestUnitOutputReplacesInvalidUTF8(t *testing.T) {
	b, _, err := seam.EncodeEntry(seam.Entry{Time: planned, Event: seam.UnitOutput{Unit: path("ops/sns"), Line: "bad \xff byte"}})
	if err != nil {
		t.Fatalf("EncodeEntry() of a line with invalid UTF-8 error = %v, want it written", err)
	}
	e, err := seam.UnmarshalEntry(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := e.Event.(seam.UnitOutput).Line, "bad � byte"; got != want {
		t.Errorf("the line read back = %q, want %q", got, want)
	}
}

// SignInStarted holds that a sign-in is under way, never its link or code:
// the record is writable by the agent (5.5.8).
func TestSignInStartedHoldsNoLinkOrCode(t *testing.T) {
	var started seam.SignInStarted
	for _, e := range sampleEntries() {
		if s, ok := e.Event.(seam.SignInStarted); ok {
			started = s
		}
	}
	b, _, err := seam.EncodeEntry(seam.Entry{Time: planned, Event: started})
	if err != nil {
		t.Fatal(err)
	}
	var line struct {
		Payload map[string]jsontext.Value `json:"payload"`
	}
	if err := json.Unmarshal(b, &line); err != nil {
		t.Fatal(err)
	}
	got := slices.Sorted(maps.Keys(line.Payload))
	if want := []string{"code_expires_at", "deletes", "user"}; !slices.Equal(got, want) {
		t.Errorf("SignInStarted's fields = %v, want only %v", got, want)
	}
}

// A type it doesn't know is told apart, so a reader can pass over what a
// later terrace writes; a value it doesn't know in a type it does is refused.
func TestUnmarshalEntryRefusesWhatItDoesntKnow(t *testing.T) {
	tests := []struct {
		name        string
		line        string
		want        error
		unknownType bool
	}{
		{"an unknown event type", `{"type":"RunDeployed","time":"2026-11-17T14:02:00Z","payload":{}}`, seam.ErrUnknownType, true},
		{"an unknown event type with no time", `{"type":"RunDeployed","payload":{}}`, seam.ErrUnknownType, true},
		{"a click held with no profile",
			`{"type":"ClickHeld","time":"2026-11-17T14:02:00Z","payload":{"question":{"round":1,"seq":1}}}`,
			seam.ErrNothingHeld, false},
		{"no event type", `{"time":"2026-11-17T14:02:00Z","payload":{}}`, seam.ErrUnknownValue, false},
		{"an unknown phase", `{"type":"Progress","time":"2026-11-17T14:02:00Z","payload":{"phase":"refresh"}}`, seam.ErrUnknownValue, false},
		{"an unknown verb", `{"type":"RunStarted","time":"2026-11-17T14:02:00Z","payload":{"verb":"deploy"}}`, config.ErrUnknownVerb, false},
		{"an unknown answer", `{"type":"Answered","time":"2026-11-17T14:02:00Z","payload":{"answer":"approvedd"}}`, seam.ErrUnknownValue, false},
		{"an unknown end", `{"type":"RunFinished","time":"2026-11-17T14:02:00Z","payload":{"end":"finished"}}`, seam.ErrUnknownValue, false},
		{"an approval by no one",
			`{"type":"Answered","time":"2026-11-17T14:02:00Z","payload":{"question":{"round":1,"seq":1},"answer":"approved"}}`,
			seam.ErrNoAnswerer, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := seam.UnmarshalEntry([]byte(tt.line))
			if !errors.Is(err, tt.want) {
				t.Errorf("UnmarshalEntry(%s) error = %v, want %v", tt.line, err, tt.want)
			}
			if unknownType := errors.Is(err, seam.ErrUnknownType); unknownType != tt.unknownType {
				t.Errorf("UnmarshalEntry(%s) error = %v, an unknown type: %v", tt.line, err, unknownType)
			}
		})
	}
}

// The encoder refuses what the decoder would: a value of a vocabulary,
// the zero value too where it isn't a member, a verb, a level and a unit's
// path.
func TestEncodeEntryRefusesWhatCantBeReadBack(t *testing.T) {
	tests := []struct {
		name  string
		event seam.Event
	}{
		{"no phase", seam.Progress{Round: 1}},
		{"no unit", seam.UnitOutput{Line: "Refreshing state..."}},
		{"no wait reason", seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{{Unit: path("data/etl")}}}},
		{"an unknown answer", seam.Answered{Answer: "approvedd"}},
		{"an approval by no one", seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved}},
		{"a rejection from nowhere", seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerRejected, By: seam.ByYou,
		}},
		{"an expiry by someone", seam.Answered{
			Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerExpired, By: seam.ByYou, Via: seam.ViaTerminal,
		}},
		{"a click held on no question", seam.ClickHeld{Profile: "acme-prod"}},
		{"a click held with no profile", seam.ClickHeld{Question: seam.Question{Round: 1, Seq: 1}}},
		{"an unknown verb", seam.RunStarted{
			Code: "k7f2", Verb: "deploy", Target: path("acme-prod"), By: seam.ByYou,
			Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		}},
		{"an unknown level", seam.RunStarted{
			Code: "k7f2", Verb: config.VerbApply, Target: path("acme-prod"), By: seam.ByYou,
			Levels: seam.TierLevels{Apply: "sometimes", Destroy: config.LevelNever},
		}},
		{"a code of another form", seam.RunStarted{
			Code: "k1f2", Verb: config.VerbApply, Target: path("acme-prod"), By: seam.ByYou,
			Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if b, _, err := seam.EncodeEntry(seam.Entry{Time: planned, Event: tt.event}); err == nil {
				t.Errorf("EncodeEntry(%+v) = %s, want it refused", tt.event, b)
			}
		})
	}
}

func applied(d time.Duration) seam.Entry {
	return seam.Entry{Time: planned, Event: seam.UnitApplied{Unit: path("ops/sns"), Duration: d}}
}

// The encoder writes a duration within MaxDuration, either way, and it reads
// back within it.
func TestTheCodecKeepsADurationWithinMaxDuration(t *testing.T) {
	for _, d := range []time.Duration{seam.MaxDuration, -seam.MaxDuration, seam.MaxDuration - 1} {
		t.Run(d.String(), func(t *testing.T) {
			b, _, err := seam.EncodeEntry(applied(d))
			if err != nil {
				t.Fatalf("EncodeEntry() of %v error = %v, want it kept", d, err)
			}
			e, err := seam.UnmarshalEntry(b)
			if err != nil || e.Event.(seam.UnitApplied).Duration.Abs() > seam.MaxDuration {
				t.Errorf("UnmarshalEntry(%s) = %+v, %v, want it within MaxDuration", b, e, err)
			}
		})
	}
}

// The encoder refuses a duration past MaxDuration, either way.
func TestTheEncoderRefusesADurationPastMaxDuration(t *testing.T) {
	for _, d := range []time.Duration{seam.MaxDuration + 1, -seam.MaxDuration - 1, math.MaxInt64 - 1} {
		t.Run(d.String(), func(t *testing.T) {
			if b, _, err := seam.EncodeEntry(applied(d)); err == nil {
				t.Errorf("EncodeEntry() of %v = %s, want it refused", d, b)
			}
		})
	}
}

// The decoder refuses a duration past MaxDuration, either way.
func TestTheDecoderRefusesADurationPastMaxDuration(t *testing.T) {
	for _, s := range []string{"1e300", "3155760000.000001", "-3155760000.000001"} {
		t.Run(s, func(t *testing.T) {
			line := `{"type":"UnitApplied","time":"2026-11-17T14:02:00Z","payload":{"unit":"ops/sns","duration":` + s + `}}`
			if _, err := seam.UnmarshalEntry([]byte(line)); err == nil {
				t.Errorf("UnmarshalEntry(%s) error = nil, want the duration refused", line)
			}
		})
	}
}

// The encoder refuses an entry with no time, or one whose year in UTC
// RFC 3339 can't write, as neither reads back.
func TestTheEncoderRefusesATimeThatWouldntReadBack(t *testing.T) {
	tests := []struct {
		name string
		at   time.Time
		want error
	}{
		{"none", time.Time{}, seam.ErrNoTime},
		{"in the year 10000", time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), seam.ErrTimeOutOfRange},
		{"in the year 0, before it in UTC", time.Date(0, 1, 1, 0, 0, 0, 0, time.FixedZone("+01:00", 3600)),
			seam.ErrTimeOutOfRange},
		{"in the year 9999, after it in UTC", time.Date(9999, 12, 31, 23, 0, 0, 0, time.FixedZone("-01:00", -3600)),
			seam.ErrTimeOutOfRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, _, err := seam.EncodeEntry(seam.Entry{Time: tt.at, Event: seam.NoteAttached{Text: "when"}})
			if !errors.Is(err, tt.want) {
				t.Errorf("EncodeEntry() at %v = %s, error %v, want %v", tt.at, b, err, tt.want)
			}
		})
	}
}

// The decoder refuses a time whose year in UTC RFC 3339 can't write, in the
// line and in a payload alike, as the encoder couldn't write it back.
func TestTheDecoderRefusesATimeOutOfRange(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{"the entry's, in the year 0, before it in UTC",
			`{"type":"UnitOutput","time":"0000-01-01T00:00:00+01:00","payload":{"unit":"0000000"}}`},
		{"the entry's, in the year 9999, after it in UTC",
			`{"type":"NoteAttached","time":"9999-12-31T23:00:00-01:00","payload":{"text":"when"}}`},
		{"a payload's", `{"type":"ApprovalWaiting","time":"2026-11-17T14:02:00Z","payload":` +
			`{"expires_at":"0000-01-01T00:00:00+01:00"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := seam.UnmarshalEntry([]byte(tt.line)); !errors.Is(err, seam.ErrTimeOutOfRange) {
				t.Errorf("UnmarshalEntry(%s) error = %v, want ErrTimeOutOfRange", tt.line, err)
			}
		})
	}
}

func TestTheCodecKeepsATimeAtTheEdgeOfItsRange(t *testing.T) {
	tests := []struct {
		name string
		at   time.Time
	}{
		{"the first instant of the year 0", time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"the last of the year 9999", time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, back, err := seam.EncodeEntry(seam.Entry{Time: tt.at, Event: seam.NoteAttached{Text: "when"}})
			if err != nil || !back.Time.Equal(tt.at) {
				t.Errorf("EncodeEntry() at %v reads back at %v, error %v, want the same time", tt.at, back.Time, err)
			}
		})
	}
}

// The decoder refuses an entry of a known type with no time.
func TestTheDecoderRefusesAnEntryWithNoTime(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{"missing", `{"type":"NoteAttached","payload":{"text":"when"}}`},
		{"zero", `{"type":"NoteAttached","time":"0001-01-01T00:00:00Z","payload":{"text":"when"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := seam.UnmarshalEntry([]byte(tt.line)); !errors.Is(err, seam.ErrNoTime) {
				t.Errorf("UnmarshalEntry(%s) error = %v, want ErrNoTime", tt.line, err)
			}
		})
	}
}

// EncodeEntry gives the entry as a reader reads it back: in UTC, with no
// monotonic reading, as the writer and its readers must agree.
func TestEncodeEntryGivesTheEntryAsItReadsBack(t *testing.T) {
	at := time.Now()

	b, back, err := seam.EncodeEntry(seam.Entry{Time: at, Event: seam.NoteAttached{Text: "when"}})
	if err != nil {
		t.Fatal(err)
	}

	read, err := seam.UnmarshalEntry(b)
	if err != nil || back.Time != read.Time || back.Time.Location() != time.UTC || back.Time != back.Time.Round(0) {
		t.Errorf("EncodeEntry() gave %v, which reads back as %v, %v, want it in UTC with no monotonic reading, the same", back.Time, read.Time, err)
	}
}

// What UnmarshalEntry reads, EncodeEntry writes, and that reads back to the
// same stored form.
func FuzzUnmarshalEntry(f *testing.F) {
	for _, e := range sampleEntries() {
		b, _, err := seam.EncodeEntry(e)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte(`{"type":"UnitOutput","time":"2026-11-17T15:02:00+01:00","payload":{"unit":"ops/sns","line":"bad \xff"}}`))
	f.Add([]byte(`{"type":"Progress","time":"2026-11-17T14:02:00Z","payload":{"phase":"plan","left":0.1}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		e, err := seam.UnmarshalEntry(b)
		if err != nil {
			return
		}
		once, _, err := seam.EncodeEntry(e)
		if err != nil {
			t.Fatalf("EncodeEntry(UnmarshalEntry(%q)) error = %v, want what was read written", b, err)
		}
		back, err := seam.UnmarshalEntry(once)
		if err != nil {
			t.Fatalf("UnmarshalEntry(%s) error = %v, want what was written read", once, err)
		}
		twice, _, err := seam.EncodeEntry(back)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(once, twice) {
			t.Errorf("stored form of %q changes on reading back:\n%s\n%s", b, once, twice)
		}
	})
}

func TestUnmarshalEntryRefusesADurationThatIsntSeconds(t *testing.T) {
	line := `{"type":"UnitApplied","time":"2026-11-17T14:02:00Z","payload":{"unit":"ops/sns","duration":"4.1s"}}`
	if _, err := seam.UnmarshalEntry([]byte(line)); err == nil {
		t.Errorf("UnmarshalEntry(%s) error = nil, want a duration refused", line)
	}
}

func TestEncodeEntryRefusesAnEntryWithNoEvent(t *testing.T) {
	if _, _, err := seam.EncodeEntry(seam.Entry{Time: planned}); err == nil {
		t.Error("EncodeEntry() of an entry with no event error = nil, want an error")
	}
}

// path is s as a unit path, which a test gives as a constant.
func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}
