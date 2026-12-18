package cli

import (
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Decision 86: the last run carries what its record says of where it
// stands: a held approval, its plan's expiry, and no end time while it
// hasn't ended.
func TestTheLastRunCarriesAHeldApproval(t *testing.T) {
	t.Parallel()
	target, err := unit.ParsePath("acme-prod/production")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, time.November, 17, 14, 0, 0, 0, time.UTC)
	expires := at.Add(time.Hour)
	q := seam.Question{Round: 1, Seq: 1}
	var st record.RunState
	for i, ev := range []seam.Event{
		seam.RunStarted{Code: "k7f2", Verb: config.VerbApply, Target: target, Tier: "production"},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: at, ExpiresAt: expires, Needs: seam.NeedClick, Units: vpcChange(target), Applies: []unit.Path{target}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: expires},
		seam.Answered{Question: q, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.ClickHeld{Question: q, Profile: "acme-prod"},
	} {
		st.Apply(seam.Entry{Time: at.Add(time.Duration(i) * time.Second), Event: ev})
	}
	if st.Held == nil {
		t.Fatalf("the record folds to %s with no held approval; the fixture is wrong", st.State)
	}

	last := lastRun([]record.RunState{st}, runs.Repo{})

	if last == nil || !last.Held || last.State != seam.StateWaiting || !last.ExpiresAt.Equal(expires) || !last.At.IsZero() {
		t.Errorf("lastRun = %+v, want waiting, held, expiring at %s, and no end time", last, expires)
	}
}

// 87.6: the last run, expired, carries how far its round had come.
func TestTheLastRunCarriesAnExpiredRoundsLapse(t *testing.T) {
	t.Parallel()
	target, err := unit.ParsePath("acme-prod/production")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, time.November, 17, 14, 0, 0, 0, time.UTC)
	expires := at.Add(time.Hour)
	q := seam.Question{Round: 1, Seq: 1}
	var st record.RunState
	for i, ev := range []seam.Event{
		seam.RunStarted{Code: "k7f2", Verb: config.VerbApply, Target: target, Tier: "production"},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: at, ExpiresAt: expires, Needs: seam.NeedClickAndSignin, Units: vpcChange(target), Applies: []unit.Path{target}},
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: expires},
		seam.Answered{Question: q, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.Answered{Question: q, Answer: seam.AnswerExpired},
	} {
		st.Apply(seam.Entry{Time: at.Add(time.Duration(i) * time.Second), Event: ev})
	}
	if st.State != seam.StateExpired {
		t.Fatalf("the record folds to %s, not expired; the fixture is wrong", st.State)
	}

	last := lastRun([]record.RunState{st}, runs.Repo{})

	if last == nil || last.State != seam.StateExpired || last.Lapse != seam.LapseSigningIn {
		t.Errorf("lastRun = %+v, want expired, waiting for the delete sign-in", last)
	}
}

// vpcChange is a round's changes: one of u's, which its round applies.
func vpcChange(u unit.Path) []seam.UnitChanges {
	return []seam.UnitChanges{{Unit: u, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_vpc.main"}}}}
}
