package cli

import (
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// 4.4.5, decision 86 rule 1: a late approve plans again only where the
// question expired with no approval landed; one approved before it
// expired, its apply not begun or its delete sign-in not given, was
// answered, so nothing says it wasn't approved.
func TestALateApprovePlansAgainOnlyWhereNothingWasApproved(t *testing.T) {
	t.Parallel()
	q := seam.Question{Round: 1, Seq: 1}
	expired := record.Answer{Answered: seam.Answered{Question: q, Answer: seam.AnswerExpired}}
	approved := record.Answer{Answered: seam.Answered{Question: q, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal}}
	earlier := record.Answer{Answered: seam.Answered{Question: seam.Question{Round: 1, Seq: 0}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal}}
	tests := []struct {
		name    string
		answers []record.Answer
		want    bool
	}{
		{"expired unanswered", []record.Answer{expired}, true},
		{"an earlier question approved", []record.Answer{earlier, expired}, true},
		{"approved, then expired", []record.Answer{approved, expired}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := &record.NotWaitingError{Run: record.RunState{State: seam.StateExpired, Question: q, Answers: tt.answers}, Asked: q, Answered: &expired}
			if got := expiredUnanswered(e); got != tt.want {
				t.Errorf("expiredUnanswered() = %v, want %v", got, tt.want)
			}
		})
	}
}
